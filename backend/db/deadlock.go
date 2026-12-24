package db

import (
	"errors"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// TransactionRetryingDeadlock runs work in a transaction, and again (three
// times at most) when MySQL rolled it back to break a deadlock.
func TransactionRetryingDeadlock(database *gorm.DB, work func(tx *gorm.DB) error) error {
	for attempt := 1; ; attempt++ {
		err := database.Transaction(work)
		var failure *mysql.MySQLError
		if attempt == 3 || !errors.As(err, &failure) || failure.Number != 1213 {
			return err
		}
	}
}
