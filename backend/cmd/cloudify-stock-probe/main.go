// Command cloudify-stock-probe reads the stock of a few SKUs from the
// tenant's Cloudify with LIST_MA_HANG, the way the app does, and prints what
// came back next to the one-SKU answer. It only reads. Run it inside the app
// container (it uses the app's database settings and encryption key):
//
//	cloudify-stock-probe -skus 1039770990020,5032421110030,KHONG-CO-MA
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	tenantID := flag.String("tenant", "", "tenant ID (default: the only tenant with erp_api_url)")
	skuList := flag.String("skus", "", "comma-separated SKUs")
	flag.Parse()
	skus := strings.Split(*skuList, ",")
	if strings.TrimSpace(*skuList) == "" {
		return errors.New("-skus is required")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := db.Connect(cfg.DSN(), true); err != nil {
		return err
	}
	defer db.Close()

	if *tenantID == "" {
		var ids []string
		db.DB.Model(&models.AppSetting{}).Where("setting_key = 'erp_api_url' AND value_plain <> ''").Distinct().Pluck("tenant_id", &ids)
		if len(ids) != 1 {
			return fmt.Errorf("pass -tenant; tenants with an ERP URL: %v", ids)
		}
		*tenantID = ids[0]
	}
	setting := func(key string) models.AppSetting {
		var s models.AppSetting
		db.DB.Where("tenant_id = ? AND setting_key = ?", *tenantID, key).First(&s)
		return s
	}
	password := setting("erp_api_password")
	plain := password.ValuePlain
	if len(password.ValueEncrypted) > 0 {
		decrypted, err := pkg.Decrypt(password.ValueEncrypted, cfg.EncryptionKey)
		if err != nil {
			return fmt.Errorf("decrypt ERP password: %w", err)
		}
		plain = string(decrypted)
	}
	client := &pkg.CloudifyClient{
		BaseURL:  strings.TrimSpace(setting("erp_api_url").ValuePlain),
		DB:       strings.TrimSpace(setting("erp_api_db").ValuePlain),
		Login:    strings.TrimSpace(setting("erp_api_username").ValuePlain),
		Password: plain,
	}
	fmt.Printf("tenant=%s erp=%s\n", *tenantID, client.BaseURL)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	started := time.Now()
	stocks, notFound, err := client.WarehouseStocks(ctx, skus)
	fmt.Printf("\n== LIST_MA_HANG (one request), %s ==\nerror: %v\nMA_KHONG_TIM_THAY: %v\n", time.Since(started).Round(time.Millisecond), err, notFound)
	for _, sku := range skus {
		sku = strings.TrimSpace(sku)
		s, ok := stocks[sku]
		if !ok {
			continue
		}
		rows, _ := json.Marshal(s.Rows)
		fmt.Printf("%s main_available=%v warehouses=%s\n", sku, s.MainAvailable(), rows)
	}

	fmt.Printf("\n== one SKU per request (old way) ==\n")
	started = time.Now()
	for _, sku := range skus {
		sku = strings.TrimSpace(sku)
		q, err := client.MainWarehouseAvailableStock(ctx, sku)
		fmt.Printf("%s main_available=%v err=%v\n", sku, q, err)
	}
	fmt.Printf("took %s\n", time.Since(started).Round(time.Millisecond))
	return nil
}
