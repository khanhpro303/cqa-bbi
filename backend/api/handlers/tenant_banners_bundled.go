package handlers

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"path"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	bundledBannersDirectory    = "bundledbanners"
	bundledBannersMigrationKey = "migration_bundled_banners_v1:"
	// Crop of the photos below from when every company showed them: a JSON
	// array of percentages in the same order.
	bundledBannerCropsKey = "banner_offsets"
)

// bundledbanners/<company slug>/ holds that company's photos in display order.
//
//go:embed bundledbanners
var bundledBanners embed.FS

// AdoptBundledBanners gives each company the photos bundled for it as its own,
// so it can delete, reorder and crop them like an upload. It happens once per
// company: from then on the list is the company's to change, even to nothing.
func AdoptBundledBanners(ctx context.Context) error {
	companies, err := bundledBanners.ReadDir(bundledBannersDirectory)
	if err != nil {
		return err
	}
	for _, company := range companies {
		if err := adoptBundledBanners(ctx, company.Name()); err != nil {
			return fmt.Errorf("company %s: %w", company.Name(), err)
		}
	}
	return nil
}

func adoptBundledBanners(ctx context.Context, slug string) error {
	var tenant models.Tenant
	var added []TenantBanner
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Locked from the first read: an upload still being saved must be seen.
		err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).Where("slug = ?", slug).Take(&tenant).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		claim := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.DataMigration{Key: bundledBannersMigrationKey + slug})
		if claim.Error != nil || claim.RowsAffected == 0 {
			return claim.Error
		}
		_, err = editTenantBanners(tx, tenant.ID, func(current []TenantBanner) ([]TenantBanner, error) {
			if len(current) > 0 {
				return current, nil // it already replaced them with its own
			}
			added, err = storeBundledBanners(tx, tenant.ID, slug)
			return added, err
		})
		return err
	})
	if err != nil {
		for _, banner := range added {
			removeTenantBannerFiles(tenant.ID, banner.ID)
		}
	}
	return err
}

// storeBundledBanners also returns what it stored before an error.
func storeBundledBanners(tx *gorm.DB, tenantID, slug string) ([]TenantBanner, error) {
	var setting models.AppSetting
	if err := tx.Where("tenant_id = ? AND setting_key = ?", tenantID, bundledBannerCropsKey).Limit(1).Find(&setting).Error; err != nil {
		return nil, err
	}
	var crops []float64
	if json.Unmarshal([]byte(setting.ValuePlain), &crops) != nil {
		crops = nil
	}
	directory := path.Join(bundledBannersDirectory, slug)
	files, err := bundledBanners.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	banners := make([]TenantBanner, 0, len(files))
	for i, file := range files {
		data, err := bundledBanners.ReadFile(path.Join(directory, file.Name()))
		if err != nil {
			return banners, err
		}
		photo, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return banners, err
		}
		offset := float64(defaultBannerOffset)
		if i < len(crops) {
			offset = crops[i]
		}
		banner, err := storeTenantBanner(tenantID, photo, offset)
		if err != nil {
			return banners, err
		}
		banners = append(banners, banner)
	}
	return banners, nil
}
