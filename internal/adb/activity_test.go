package adb

import (
	"context"
	"testing"
)

func TestRunningUIDsUsesPinnedTransportAndIgnoresDeadProcesses(t *testing.T) {
	client := fakeADB(t, `
test "$*" = '-t 7 shell ps -A -o UID,PID,S'
printf '  UID  PID S\r\n    0    1 S\r\n  812   40 Z\r\n10101  700 R\r\n10101  702 S\r\n10102  800 X\r\n'
`)
	client, err := client.WithTransportID("7")
	if err != nil {
		t.Fatal(err)
	}
	uids, err := client.RunningUIDs(context.Background(), "emulator-5554")
	if err != nil || len(uids) != 2 {
		t.Fatalf("running UIDs %v, error %v", uids, err)
	}
	for _, uid := range []uint32{0, 10101} {
		if _, found := uids[uid]; !found {
			t.Fatalf("running UID %d missing", uid)
		}
	}
}

func TestRunningUIDsRejectsUnsupportedOrIncompleteOutput(t *testing.T) {
	for _, script := range []string{
		`exit 19`,
		`printf 'UID PID S\n'`,
		`printf 'UID PID S\n10100 111 R\ninvalid row\n'`,
		`printf 'USER PID S\nu0_a101 111 S\n'`,
	} {
		client := fakeADB(t, script)
		uids, err := client.RunningUIDs(context.Background(), "test-device")
		if err == nil || uids != nil {
			t.Fatalf("incomplete snapshot returned %v, %v", uids, err)
		}
	}
}
