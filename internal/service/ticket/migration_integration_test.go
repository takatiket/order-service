//go:build integration

package ticket

import (
	"errors"
	"testing"

	"github.com/golang-migrate/migrate/v4"
)

// 1.2: migration baru bisa turun & naik lagi dengan bersih.
func TestMigrations_DownUpRoundTrip(t *testing.T) {
	m, err := newMigrate(testDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	before, dirty, err := m.Version()
	if err != nil || dirty {
		t.Fatalf("version = %d dirty=%v err=%v", before, dirty, err)
	}

	// turunkan 4 langkah (000016 .. 000013) lalu naik lagi.
	if err := m.Steps(-4); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		t.Fatalf("up: %v", err)
	}

	after, dirty, err := m.Version()
	if err != nil || dirty || after != before {
		t.Fatalf("after round trip version = %d dirty=%v err=%v, want %d", after, dirty, err, before)
	}
}
