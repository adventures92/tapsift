package adb

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// RunningUIDs reports UIDs with a process observed in the device's ps snapshot.
// Visibility is limited to processes that the Android shell can inspect.
func (c Client) RunningUIDs(ctx context.Context, serial string) (map[uint32]struct{}, error) {
	if err := validateSerial(serial); err != nil {
		return nil, err
	}
	data, err := c.output(ctx, "list running processes", "-s", serial, "shell", "ps", "-A", "-o", "UID,PID,S")
	if err != nil {
		return nil, err
	}
	uids := make(map[uint32]struct{})
	header, observed := false, false
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if !header && slices.Equal(fields, []string{"UID", "PID", "S"}) {
			header = true
			continue
		}
		if !header || len(fields) != 3 {
			return nil, fmt.Errorf("list running processes: %w", errUnexpectedOutput)
		}
		uid, uidErr := strconv.ParseUint(fields[0], 10, 32)
		pid, pidErr := strconv.ParseUint(fields[1], 10, 31)
		if uidErr != nil || pidErr != nil || pid == 0 || len(fields[2]) != 1 || !strings.ContainsAny(fields[2], "RSDTtZXxKWPI") {
			return nil, fmt.Errorf("list running processes: %w", errUnexpectedOutput)
		}
		observed = true
		if !strings.ContainsAny(fields[2], "ZXx") {
			uids[uint32(uid)] = struct{}{}
		}
	}
	if !observed {
		return nil, fmt.Errorf("list running processes: %w", errUnexpectedOutput)
	}
	return uids, nil
}
