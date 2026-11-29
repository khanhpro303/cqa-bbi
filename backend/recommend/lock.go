package recommend

import (
	"context"
	"database/sql"
	"log"

	"gorm.io/gorm"
)

// acquireDBLock takes a MySQL named lock (GET_LOCK, no wait) on a connection
// of its own and keeps it until release. ok is false when another session
// holds it. The lock also ends if that connection drops.
func acquireDBLock(ctx context.Context, gdb *gorm.DB, name string) (release func(), ok bool, err error) {
	sqlDB, err := gdb.DB()
	if err != nil {
		return nil, false, err
	}
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return nil, false, err
	}
	var got sql.NullInt64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, 0)", name).Scan(&got); err != nil {
		conn.Close()
		return nil, false, err
	}
	if !got.Valid || got.Int64 != 1 {
		conn.Close()
		return nil, false, nil
	}
	return func() {
		if _, err := conn.ExecContext(context.Background(), "SELECT RELEASE_LOCK(?)", name); err != nil {
			log.Printf("[recommend] release lock %s: %v", name, err)
		}
		conn.Close()
	}, true, nil
}
