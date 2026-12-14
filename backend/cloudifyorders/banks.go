package cloudifyorders

import "strings"

// bankShortNames maps NAPAS bank BINs (the VietQR bank id saved with a
// payment account) to the name customers know. A BIN not listed is shown as
// its number.
var bankShortNames = map[string]string{
	"970436": "Vietcombank", "970415": "VietinBank", "970418": "BIDV", "970405": "Agribank",
	"970407": "Techcombank", "970422": "MB Bank", "970416": "ACB", "970432": "VPBank",
	"970403": "Sacombank", "970423": "TPBank", "970441": "VIB", "970443": "SHB",
	"970437": "HDBank", "970448": "OCB", "970426": "MSB", "970440": "SeABank",
	"970431": "Eximbank", "970449": "LPBank", "970428": "Nam A Bank", "970409": "Bac A Bank",
	"970425": "ABBANK", "970427": "VietABank", "970412": "PVcomBank", "970429": "SCB",
	"970452": "KienlongBank", "970400": "Saigonbank", "970419": "NCB", "970433": "Vietbank",
}

// BankShortName is the bank's common name for a BIN, or "" when unknown.
func BankShortName(bin string) string {
	return bankShortNames[strings.TrimSpace(bin)]
}
