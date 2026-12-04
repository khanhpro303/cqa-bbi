package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/vietbui/chat-quality-agent/reconciliation"
)

func main() {
	customer := flag.String("customer", "", "customer code for the operator-selected fixture")
	year := flag.Int("year", 0, "reconciliation period year")
	month := flag.Int("month", 0, "reconciliation period month")
	pdf := flag.Bool("pdf", false, "verify read-only PDF export without saving the file")
	flag.Parse()
	if *customer == "" || *year < 1 || *year > 9999 || *month < 1 || *month > 12 || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	check, err := reconciliation.CheckGoogleSource(ctx, *customer, *year, *month, *pdf)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("Drive and Sheets verified. Period %s, %d numeric summary fields.\n", check.Period, check.FieldCount)
	if *pdf {
		fmt.Printf("PDF export verified (%d bytes).\n", check.PDFBytes)
	}
}
