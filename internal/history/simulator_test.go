package history

import (
	"testing"

	"github.com/adventures92/tapsift/internal/logcat"
)

func TestSimulatorHistoryIdentityAndReplay(t *testing.T) {
	const udid = "01234567-89AB-CDEF-0123-456789ABCDEF"
	for _, scope := range []string{"app_process_path", "all_simulator"} {
		t.Run(scope, func(t *testing.T) {
			repo, _ := repository(t, Limits{})
			meta := Metadata{Source: "simulator", Scope: scope, Device: udid, Target: "ios:" + udid}
			if scope == "app_process_path" {
				meta.App = "dev.example.app"
			}
			writer := begin(t, repo, meta)
			if err := writer.Append(logcat.Event{Message: "synthetic iOS event", Raw: "synthetic iOS event"}); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(StatusCompleted); err != nil {
				t.Fatal(err)
			}
			session, err := repo.Load(writer.Metadata().ID)
			if err != nil || session.Metadata.Source != "simulator" || session.Metadata.Scope != scope ||
				session.Metadata.Target != meta.Target || session.Metadata.App != meta.App || len(session.Records) != 1 {
				t.Fatalf("simulator replay: %+v, %v", session, err)
			}
		})
	}
	valid := Metadata{Source: "simulator", Scope: "app_process_path", Device: udid, Target: "ios:" + udid, App: "dev.example.app"}
	uid := uint32(1)
	for name, mutate := range map[string]func(*Metadata){
		"target mismatch": func(m *Metadata) { m.Target = "ios:another" },
		"invalid UDID":    func(m *Metadata) { m.Device = "booted"; m.Target = "ios:booted" },
		"lowercase UDID":  func(m *Metadata) { m.Device = "01234567-89ab-cdef-0123-456789abcdef"; m.Target = "ios:" + m.Device },
		"UID":             func(m *Metadata) { m.UID = &uid },
		"no app":          func(m *Metadata) { m.App = "" },
		"all with app":    func(m *Metadata) { m.Scope = "all_simulator" },
		"input":           func(m *Metadata) { m.Input = "file" },
	} {
		t.Run(name, func(t *testing.T) {
			meta := valid
			mutate(&meta)
			if err := meta.validateIdentity(); err == nil {
				t.Fatalf("accepted invalid simulator identity: %+v", meta)
			}
		})
	}
}
