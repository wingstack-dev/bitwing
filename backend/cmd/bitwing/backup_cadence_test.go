package main

import (
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/backup"
)

// A serve check that runs just before the newest snapshot turns a day old must
// not push the next snapshot out by a whole check period. Serve checks at
// startup, so a snapshot lands moments after a check, as it did on a ledger
// host whose daemon restarted at 11:16 and snapshotted at 11:17.
func TestServeBackupCadenceStaysNearDaily(t *testing.T) {
	snapshotLag := 2 * time.Minute
	for k := 1; ; k++ {
		age := time.Duration(k)*backupCheckInterval - snapshotLag
		if backup.ShouldBackupNow(age, true, backupInterval) {
			if limit := backupInterval + 2*time.Hour; age > limit {
				t.Fatalf("next snapshot after %v, want at most %v", age, limit)
			}
			return
		}
		if k > 1000 {
			t.Fatal("no snapshot ever became due")
		}
	}
}
