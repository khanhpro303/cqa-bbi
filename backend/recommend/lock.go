package recommend

import (
	"context"
	"database/sql"
	"log"
	"sync"
	"time"

	"gorm.io/gorm"
)

// dbLock is a MySQL named lock (GET_LOCK) held on a connection of its own.
// MySQL frees it if that connection drops, so it is pinged while held and
// checked again before anything is published.
type dbLock struct {
	name string
	conn *sql.Conn
	mu   sync.Mutex // one statement at a time on conn
	stop chan struct{}
	done chan struct{}
}

const (
	dbLockPing    = time.Minute
	dbLockTimeout = 10 * time.Second // per statement on the lock connection
)

// acquireDBLock takes the lock without waiting. ok is false when another
// session holds it.
func acquireDBLock(ctx context.Context, gdb *gorm.DB, name string) (lk *dbLock, ok bool, err error) {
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
	lk = &dbLock{name: name, conn: conn, stop: make(chan struct{}), done: make(chan struct{})}
	go lk.keepAlive()
	return lk, true, nil
}

func (lk *dbLock) keepAlive() {
	defer close(lk.done)
	t := time.NewTicker(dbLockPing)
	defer t.Stop()
	for {
		select {
		case <-lk.stop:
			return
		case <-t.C:
			lk.mu.Lock()
			ctx, cancel := context.WithTimeout(context.Background(), dbLockTimeout)
			err := lk.conn.PingContext(ctx)
			cancel()
			lk.mu.Unlock()
			if err != nil {
				log.Printf("[recommend] lock %s connection lost: %v", lk.name, err)
				return
			}
		}
	}
}

// Held reports whether this connection still owns the lock.
func (lk *dbLock) Held(ctx context.Context) bool {
	lk.mu.Lock()
	defer lk.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, dbLockTimeout)
	defer cancel()
	var mine sql.NullInt64
	if err := lk.conn.QueryRowContext(ctx, "SELECT IS_USED_LOCK(?) = CONNECTION_ID()", lk.name).Scan(&mine); err != nil {
		return false
	}
	return mine.Valid && mine.Int64 == 1
}

// Release frees the lock and its connection.
func (lk *dbLock) Release() {
	close(lk.stop)
	<-lk.done
	lk.mu.Lock()
	defer lk.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), dbLockTimeout)
	defer cancel()
	if _, err := lk.conn.ExecContext(ctx, "SELECT RELEASE_LOCK(?)", lk.name); err != nil {
		log.Printf("[recommend] release lock %s: %v", lk.name, err)
	}
	lk.conn.Close()
}
