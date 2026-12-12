package admission

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func receiptJSON(observed, expires int64, remaining int) string {
	return `{"observed_at":` + itoa(observed) + `,"expires_at":` + itoa(expires) + `,"remaining_percent":` + itoa(int64(remaining)) + `}`
}

func itoa(v int64) string { return fmt.Sprintf("%d", v) }

func writeBudget(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "budget.json")
	if err := os.WriteFile(p, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestValidateReceipt(t *testing.T) {
	now := time.Unix(1000, 0)
	for name, body := range map[string]string{
		"valid":   receiptJSON(900, 1100, 40),
		"future":  receiptJSON(1001, 1100, 40),
		"expired": receiptJSON(900, 1000, 40),
		"stale":   receiptJSON(600, 1100, 40),
		"low":     receiptJSON(900, 1100, 10),
		"missing": `{"expires_at":1100,"remaining_percent":40}`,
	} {
		err := validateReceipt([]byte(body), 20, now)
		if name == "valid" && err != nil {
			t.Fatalf("valid receipt rejected: %v", err)
		}
		if name != "valid" && err == nil {
			t.Fatalf("%s receipt accepted", name)
		}
	}
}

func TestCheckBudgetDisabledOrFailClosed(t *testing.T) {
	if err := Check(0, filepath.Join(t.TempDir(), "missing"), 0, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := Check(0, filepath.Join(t.TempDir(), "missing"), 20, time.Unix(1000, 0)); err == nil {
		t.Fatal("missing budget accepted")
	}
}

func TestCheckThresholdValidation(t *testing.T) {
	if err := Check(101, "", 0, time.Now()); err == nil {
		t.Fatal("invalid threshold accepted")
	}
	if err := Check(0, "", -1, time.Now()); err == nil {
		t.Fatal("negative threshold accepted")
	}
}

func TestParseDarwinVMStatPageSizes(t *testing.T) {
	for _, tc := range []struct {
		name       string
		page, free uint64
	}{{"4k", 4096, 6}, {"16k", 16384, 9}} {
		t.Run(tc.name, func(t *testing.T) {
			vm := fmt.Sprintf("Mach Virtual Memory Statistics: (page size of %d bytes)\nPages free: %d.\nPages inactive: 2.\nPages speculative: 1.\n", tc.page, tc.free)
			page, got, err := parseDarwinVMStat(vm)
			if err != nil || page != tc.page || got != tc.free+3 {
				t.Fatalf("got page=%d free=%d err=%v", page, got, err)
			}
		})
	}
}

func TestParseDarwinVMStatRequiresPageSize(t *testing.T) {
	if _, _, err := parseDarwinVMStat("Pages free: 1.\n"); err == nil {
		t.Fatal("missing page size accepted")
	}
}

func TestValidateReceiptRejectsTrailingData(t *testing.T) {
	if err := validateReceipt([]byte(receiptJSON(900, 1100, 40)+" {}"), 20, time.Unix(1000, 0)); err == nil {
		t.Fatal("trailing JSON accepted")
	}
}
