package cloudifyorders

import (
	"errors"

	"golang.org/x/image/font/opentype"
)

// ReportFonts returns the embedded Noto Sans regular and bold faces (they
// cover Vietnamese), so other images, such as the daily report chart, share
// the receipt's fonts instead of embedding their own copy.
func ReportFonts() (regular, bold *opentype.Font, err error) {
	if err := errors.Join(receiptRegularFontErr, receiptBoldFontErr); err != nil {
		return nil, nil, err
	}
	return receiptRegularFont, receiptBoldFont, nil
}
