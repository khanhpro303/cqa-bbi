package handlers

import (
	"os"
	"testing"

	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/fileread"
)

// Handler tests count the Cloudify stock requests each flow makes and change
// fixture stock between steps, so the short live-stock cache is off here; it
// has its own tests in engine.
func TestMain(m *testing.M) {
	fileread.ServeChild()
	engine.WarehouseAvailableStockTTL = 0
	os.Exit(m.Run())
}
