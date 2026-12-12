// Package admission evaluates the evidence required before starting work.
package admission

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const maxBudgetAge = 300 * time.Second

type receipt struct {
	ObservedAt       int64 `json:"observed_at"`
	ExpiresAt        int64 `json:"expires_at"`
	RemainingPercent int   `json:"remaining_percent"`
}

// Check fails closed when enabled evidence is missing, malformed, stale, or
// below its threshold. A zero threshold disables that gate.
func Check(minFreePercent int, budgetFile string, minimumRemaining int, now time.Time) error {
	if minFreePercent < 0 || minFreePercent > 100 || minimumRemaining < 0 || minimumRemaining > 100 {
		return errors.New("admission: invalid threshold")
	}
	if minFreePercent > 0 {
		free, err := sampleFreePercent()
		if err != nil {
			return fmt.Errorf("admission: memory evidence: %w", err)
		}
		if free < minFreePercent {
			return fmt.Errorf("admission: free memory %d%% below %d%%", free, minFreePercent)
		}
	}
	if minimumRemaining > 0 {
		data, err := os.ReadFile(budgetFile)
		if err != nil {
			return fmt.Errorf("admission: budget evidence: %w", err)
		}
		if err := validateReceipt(data, minimumRemaining, now); err != nil {
			return fmt.Errorf("admission: %w", err)
		}
	}
	return nil
}

func validateReceipt(data []byte, minimum int, now time.Time) error {
	var r receipt
	dec := json.NewDecoder(strings.NewReader(string(data)))
	if err := dec.Decode(&r); err != nil {
		return fmt.Errorf("invalid budget JSON: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return errors.New("invalid budget JSON: trailing data")
		}
		return fmt.Errorf("invalid budget JSON: trailing data: %w", err)
	}
	if r.ObservedAt <= 0 || r.ExpiresAt <= 0 {
		return errors.New("budget timestamps are required")
	}
	if r.RemainingPercent < 0 || r.RemainingPercent > 100 || minimum < 0 || minimum > 100 {
		return errors.New("invalid budget percentage")
	}
	if r.ObservedAt > r.ExpiresAt {
		return errors.New("budget observation expires before it was taken")
	}
	sec := now.Unix()
	if r.ObservedAt > sec || r.ExpiresAt <= sec {
		return errors.New("budget receipt is not current")
	}
	if sec-r.ObservedAt > int64(maxBudgetAge/time.Second) {
		return errors.New("budget receipt is stale")
	}
	if r.RemainingPercent < minimum {
		return fmt.Errorf("budget remaining %d%% below %d%%", r.RemainingPercent, minimum)
	}
	return nil
}

func sampleFreePercent() (int, error) {
	if runtime.GOOS == "linux" {
		return linuxFreePercent()
	}
	if runtime.GOOS == "darwin" {
		return darwinFreePercent()
	}
	return 0, errors.New("unsupported operating system")
}

func linuxFreePercent() (int, error) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, err
	}
	var available, total uint64
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "MemAvailable:" {
			available, err = strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return 0, err
			}
		}
		if len(fields) >= 2 && fields[0] == "MemTotal:" {
			total, err = strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return 0, err
			}
		}
	}
	if available == 0 || total == 0 || available > total {
		return 0, errors.New("invalid /proc/meminfo")
	}
	return int(available * 100 / total), nil
}

func darwinFreePercent() (int, error) {
	vm, err := boundedCommand("/usr/bin/vm_stat")
	if err != nil {
		return 0, err
	}
	sys, err := boundedCommand("/usr/sbin/sysctl", "-n", "hw.memsize")
	if err != nil {
		return 0, err
	}
	pageSize, freePages, err := parseDarwinVMStat(vm)
	if err != nil {
		return 0, err
	}
	total, err := strconv.ParseUint(strings.TrimSpace(sys), 10, 64)
	if err != nil || total == 0 {
		return 0, errors.New("invalid hw.memsize")
	}
	return int(freePages * pageSize * 100 / total), nil
}

// parseDarwinVMStat parses vm_stat output across macOS page-size variants.
// The header may be prefixed by "Mach Virtual Memory Statistics:".
func parseDarwinVMStat(vm string) (uint64, uint64, error) {
	var pageSize, freePages uint64
	for _, line := range strings.Split(vm, "\n") {
		if strings.Contains(line, "page size of") {
			parts := strings.Fields(line)
			for i, part := range parts {
				if part == "of" && i+1 < len(parts) && i+2 < len(parts) && parts[i+2] == "bytes)" {
					n, err := strconv.ParseUint(parts[i+1], 10, 64)
					if err != nil || n == 0 {
						return 0, 0, errors.New("invalid vm_stat page size")
					}
					pageSize = n
				}
			}
		}
		if strings.HasPrefix(line, "Pages free") || strings.HasPrefix(line, "Pages inactive") || strings.HasPrefix(line, "Pages speculative") {
			parts := strings.Fields(line)
			if len(parts) < 3 {
				return 0, 0, errors.New("invalid vm_stat")
			}
			n, err := strconv.ParseUint(strings.TrimSuffix(parts[len(parts)-1], "."), 10, 64)
			if err != nil {
				return 0, 0, err
			}
			freePages += n
		}
	}
	if pageSize == 0 {
		return 0, 0, errors.New("vm_stat page size is missing")
	}
	return pageSize, freePages, nil
}

func boundedCommand(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"LC_ALL=C"}
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if len(out) > 64*1024 {
		return "", errors.New("system output too large")
	}
	return string(out), nil
}
