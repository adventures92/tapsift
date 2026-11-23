package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/devices"
	"github.com/adventures92/tapsift/internal/history"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/adventures92/tapsift/internal/preferences"
	"github.com/adventures92/tapsift/internal/simulator"
)

const historyCapacity = 10_000

// Options sets the initial capture source and optional live target.
type Options struct {
	ADBPath      string
	File         string
	Demo         bool
	DemoLog      []byte
	App          string
	Device       string
	EmulatorPath string
	XcrunPath    string
	HistoryDir   string
	Session      string
	Save         bool
}

// Run opens an interactive Logcat session.
func Run(ctx context.Context, options Options) error {
	sources := 0
	if options.Demo {
		sources++
	}
	if options.File != "" {
		sources++
	}
	if options.Session != "" {
		sources++
	}
	if sources > 1 {
		return errors.New("choose demo, file, or saved session")
	}
	if options.Session != "" && options.Save {
		return errors.New("saved session replay cannot be recorded again")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := newModel(ctx, options)
	_, err := tea.NewProgram(m, tea.WithContext(ctx)).Run()
	cancel()
	return errors.Join(err, m.finishRecordings())
}

type overlay int

const (
	overlayNone overlay = iota
	overlayDevices
	overlayApps
	overlaySearch
	overlayTag
	overlayRegex
	overlayPalette
	overlayHelp
	overlayDetail
	overlayHistory
)

type model struct {
	ctx              context.Context
	options          Options
	client           adb.Client
	config           preferences.Config
	configPath       string
	lifecycle        *devices.Service
	targets          []devices.Target
	activeTargetID   string
	lifecycleCancel  context.CancelFunc
	lifecycleRequest uint64
	lifecycleStatus  string
	recording        *recording
	recordings       []*recording
	historyEntries   []history.Metadata
	historyRequest   uint64
	replaying        bool
	replayMetadata   *history.Metadata
	captureStatus    history.Status

	width, height    int
	devices          []adb.Device
	deviceView       deviceViewMode
	demoBooted       map[string]bool
	apps             []adb.Package
	device           adb.Device
	app              adb.Package
	simulatorApps    map[string]simulator.App
	simulatorPath    string
	discovery        uint64
	loading          string
	status           string
	problem          string
	appView          appViewMode
	processUIDs      map[uint32]struct{}
	packageUIDCounts map[uint32]int
	activityPending  bool
	activityProblem  string

	store         *logcat.Store
	visible       []logcat.Event
	frozen        []logcat.Event
	frozenEvicted uint64
	paused        bool
	follow        bool
	cursor        int
	minPriority   logcat.Priority
	query         string
	tag           string
	regex         string
	filterDraft   filterState
	matcher       logcat.Matcher
	filterProblem string
	source        string
	stream        *capture
	generation    uint64
	complete      bool
	viewOverlay   overlay
	input         string
	choice        int
	detail        logcat.Event
	detailOffset  int
}

func newModel(ctx context.Context, options Options) *model {
	m := &model{ctx: ctx, options: options, store: logcat.NewStore(historyCapacity), follow: true, width: 100, height: 28}
	switch {
	case options.Session != "":
		m.replaying = true
		m.source = "Saved session " + options.Session
	case options.Demo:
		m.source = "DEMO"
		m.status = "Reading simulated logs"
	case options.File != "":
		m.source = options.File
		m.status = "Reading log file"
	default:
		m.source = "Android Logcat"
		var err error
		m.configPath, err = preferences.DefaultPath()
		if err == nil {
			m.config, err = preferences.Load(m.configPath)
		}
		if err != nil {
			m.problem = "Read preferences: " + err.Error()
			m.configPath = ""
		}
	}
	return m
}

func (m *model) offline() bool { return m.replaying || m.options.Demo || m.options.File != "" }

func (m *model) Init() tea.Cmd {
	if m.options.Session != "" {
		return m.loadHistory(m.options.Session)
	}
	if m.options.Demo {
		return m.initDemo()
	}
	if m.options.File != "" {
		path := m.options.File
		return m.startCapture(func(_ context.Context, emit func(logcat.Event) error) error {
			file, err := os.Open(path)
			if err != nil {
				return err
			}
			defer file.Close()
			return logcat.Read(file, emit)
		})
	}
	return m.discoverDevices(true)
}

type devicesLoaded struct {
	request   uint64
	initial   bool
	devices   []adb.Device
	err       error
	targets   []devices.Target
	issues    []devices.Issue
	reconnect string
}

type appsLoaded struct {
	request uint64
	initial bool
	apps    []adb.Package
	err     error
	uids    map[uint32]struct{}
}

func (m *model) discoverDevices(initial bool) tea.Cmd {
	if m.options.Demo {
		focused := m.focusedDeviceID()
		m.discovery++
		m.historyRequest++
		m.loading = ""
		m.devices, m.targets = m.demoInventory()
		m.focusDeviceID(focused, m.choice)
		return nil
	}
	return m.discoverDevicesIntent(initial, "")
}

func (m *model) discoverDevicesIntent(initial bool, reconnect string) tea.Cmd {
	m.historyRequest++
	m.discovery++
	m.loading = "Finding devices"
	ctx, service, request := m.ctx, m.ensureLifecycle(), m.discovery
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		inventory := service.Discover(ctx)
		var connected []adb.Device
		for _, target := range inventory.Targets {
			if target.Kind != devices.KindIOSSimulator && target.Serial != "" {
				connected = append(connected, adb.Device{Serial: target.Serial, State: target.State, Model: target.Name, TransportID: target.TransportID})
			}
		}
		return devicesLoaded{request: request, initial: initial, devices: connected, targets: inventory.Targets, issues: inventory.Issues, err: ctx.Err(), reconnect: reconnect}
	}
}

func (m *model) discoverApps(initial bool) tea.Cmd {
	if m.isIOS() {
		return m.discoverSimulatorApps(initial)
	}
	m.discovery++
	if m.options.Demo {
		apps, uids := demoApps(m.activeTargetID)
		return m.applyApps(appsLoaded{request: m.discovery, initial: initial, apps: apps, uids: uids})
	}
	m.loading = "Finding installed apps"
	ctx, client, serial, request := m.ctx, m.client, m.device.Serial, m.discovery
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		apps, err := client.Packages(ctx, serial)
		return appsLoaded{request: request, initial: initial, apps: apps, err: err}
	}
}

func (m *model) applyDevices(msg devicesLoaded) tea.Cmd {
	if msg.request != m.discovery {
		return nil
	}
	m.loading = ""
	if msg.err != nil {
		m.problem = "Device discovery: " + msg.err.Error()
		return nil
	}
	focused := m.focusedDeviceID()
	m.devices = msg.devices
	m.targets = msg.targets
	if len(msg.issues) > 0 {
		parts := make([]string, 0, len(msg.issues))
		for _, issue := range msg.issues {
			parts = append(parts, issue.Source+": "+issue.Message)
		}
		m.problem = strings.Join(parts, "; ")
	}
	m.focusDeviceID(focused, m.choice)
	if msg.reconnect != "" {
		expected := msg.reconnect
		for _, target := range m.targets {
			if target.ID == expected && restorableTarget(target) {
				if target.Kind == devices.KindIOSSimulator {
					return m.selectSimulator(target, true)
				}
				return m.selectDeviceWithID(adb.Device{Serial: target.Serial, State: target.State, Model: target.Name, TransportID: target.TransportID}, target.ID, true)
			}
		}
		m.problem = "Reconnect refused: the original target is unavailable. Select a target explicitly."
		return nil
	}
	if !msg.initial {
		return nil
	}
	if m.options.Device != "" {
		if strings.HasPrefix(m.options.Device, "ios:") {
			udid, err := simulator.CanonicalUDID(strings.TrimPrefix(m.options.Device, "ios:"))
			if err == nil {
				for _, target := range m.targets {
					if target.ID == "ios:"+udid && restorableTarget(target) {
						return m.selectSimulator(target, true)
					}
				}
			}
			m.problem = "Requested simulator is unavailable or stopped; select it to boot."
			m.open(overlayDevices)
			return nil
		}
		for _, device := range m.devices {
			if device.Serial == m.options.Device && connectedState(device.State) {
				return m.selectDevice(device, true)
			}
		}
		m.problem = "Requested device is unavailable: " + m.options.Device
	} else if m.config.SelectedTarget != "" {
		for _, target := range m.targets {
			if target.ID == m.config.SelectedTarget && restorableTarget(target) {
				if target.Kind == devices.KindIOSSimulator {
					return m.selectSimulator(target, true)
				}
				return m.selectDeviceWithID(adb.Device{Serial: target.Serial, State: target.State, Model: target.Name, TransportID: target.TransportID}, target.ID, true)
			}
		}
		m.problem = "Remembered target is unavailable. Choose a target; stopped emulators require Enter to start."
	} else {
		var ready []adb.Device
		for _, device := range m.devices {
			if restorableTarget(devices.Target{ID: m.targetIDForSerial(device.Serial), Serial: device.Serial, State: device.State, TransportID: device.TransportID}) {
				ready = append(ready, device)
			}
		}
		if len(ready) == 1 {
			return m.selectDevice(ready[0], true)
		}
	}
	m.open(overlayDevices)
	return nil
}

func (m *model) applyApps(msg appsLoaded) tea.Cmd {
	if msg.request != m.discovery {
		return nil
	}
	m.loading = ""
	if msg.err != nil {
		m.problem = "App discovery: " + msg.err.Error()
		return nil
	}
	selected := m.appChoiceName()
	m.apps = msg.apps
	m.packageUIDCounts = make(map[uint32]int)
	for _, app := range m.apps {
		if app.UID != nil {
			m.packageUIDCounts[*app.UID]++
		}
	}
	m.sortApps()
	if m.options.Demo {
		m.processUIDs = msg.uids
	}
	if msg.initial {
		name := m.options.App
		if name == "" {
			name = m.config.AppForTarget(m.activeTargetID)
		}
		for _, app := range m.apps {
			if app.Name == name && app.UID != nil {
				return m.startAppCapture(app)
			}
		}
		if m.options.App != "" {
			m.problem = "Requested app has no available UID: " + m.options.App
		}
		m.open(overlayApps)
	}
	if selected == "" {
		selected = m.config.AppForTarget(m.activeTargetID)
	}
	m.focusAppChoice(selected, m.choice)
	if m.options.Demo {
		return nil
	}
	return m.discoverAppActivity(msg.request)
}

func (m *model) selectDevice(device adb.Device, initial bool) tea.Cmd {
	return m.selectDeviceWithID(device, m.targetIDForSerial(device.Serial), initial)
}

func (m *model) selectDeviceWithID(device adb.Device, targetID string, initial bool) tea.Cmd {
	if !connectedState(device.State) {
		m.problem = "Device " + device.Serial + " is " + device.State
		return nil
	}
	if strings.HasPrefix(targetID, "avd:") && device.TransportID == "" {
		m.problem = "Refresh targets: this AVD has no verified ADB transport. Update Platform Tools if necessary."
		return nil
	}
	client := adb.New(m.ensureLifecycle().ADBPath())
	if device.TransportID != "" {
		var err error
		client, err = client.WithTransportID(device.TransportID)
		if err != nil {
			m.problem = "Select transport: " + err.Error()
			return nil
		}
	}
	if m.device.Serial != device.Serial || m.activeTargetID != targetID || m.device.TransportID != device.TransportID {
		m.resetCapture()
		m.app = adb.Package{}
		m.apps = nil
		m.appView = appsAll
		m.resetActivity()
	}
	m.device = device
	m.client = client
	m.source = "Android Logcat"
	m.activeTargetID = targetID
	m.config.SelectedTarget = targetID
	m.problem = ""
	m.savePreferences()
	if initial {
		m.open(overlayNone)
		return m.discoverApps(true)
	}
	return m.openAppPicker()
}

func (m *model) selectApp(app adb.Package) tea.Cmd {
	if m.isIOS() {
		return m.selectSimulatorApp(app.Name)
	}
	if app.UID == nil {
		m.problem = "UID unavailable for " + app.Name
		return nil
	}
	if m.app.Name == app.Name && m.app.UID != nil && *m.app.UID == *app.UID &&
		!m.replaying && (m.stream != nil || m.options.Demo && m.complete) {
		m.open(overlayNone)
		return nil
	}
	return m.startAppCapture(app)
}

func (m *model) startAppCapture(app adb.Package) tea.Cmd {
	m.resetCapture()
	m.loading = ""
	m.activityPending = false
	m.open(overlayNone)
	m.app = app
	m.options.App = app.Name
	m.status = "Starting capture"
	m.problem = ""
	m.config.SelectOnTarget(m.activeTargetID, app.Name)
	m.savePreferences()
	if m.options.Demo {
		return m.startDemoCapture(app)
	}
	client, serial, uid := m.client, m.device.Serial, app.UID
	return m.startCapture(func(ctx context.Context, emit func(logcat.Event) error) error {
		return client.Stream(ctx, serial, uid, emit)
	})
}

type capture struct {
	ctx    context.Context
	cancel context.CancelFunc
	items  chan logcat.Event
	done   chan error
}

type captured struct {
	generation uint64
	events     []logcat.Event
	done       bool
	err        error
}

func (m *model) startCapture(read func(context.Context, func(logcat.Event) error) error) tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	stream := &capture{ctx, cancel, make(chan logcat.Event, 256), make(chan error, 1)}
	m.stream = stream
	m.generation++
	go func() {
		stream.done <- read(ctx, func(event logcat.Event) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case stream.items <- event:
				return nil
			}
		})
		close(stream.items)
	}()
	var save tea.Cmd
	if m.options.Save && !m.replaying {
		save = m.beginRecording(nil, 0)
	}
	return tea.Batch(readCapture(stream, m.generation), save)
}

func readCapture(stream *capture, generation uint64) tea.Cmd {
	return func() tea.Msg {
		msg := captured{generation: generation}
		select {
		case <-stream.ctx.Done():
			return nil
		case event, ok := <-stream.items:
			if !ok {
				msg.done, msg.err = true, <-stream.done
				return msg
			}
			msg.events = append(msg.events, event)
		}
		flush := time.NewTimer(16 * time.Millisecond)
		defer flush.Stop()
		for len(msg.events) < cap(stream.items) {
			select {
			case <-stream.ctx.Done():
				return nil
			case <-flush.C:
				return msg
			case event, ok := <-stream.items:
				if !ok {
					msg.done, msg.err = true, <-stream.done
					return msg
				}
				msg.events = append(msg.events, event)
			}
		}
		return msg
	}
}

func (m *model) resetCapture() {
	m.cancelTargetWait()
	m.discovery++
	m.historyRequest++
	if m.recording != nil {
		m.recording.stop(history.StatusInterrupted)
		m.recording = nil
	}
	if m.stream != nil {
		m.stream.cancel()
		m.stream = nil
	}
	m.generation++
	m.store.Clear()
	m.visible, m.frozen = nil, nil
	m.frozenEvicted = 0
	m.detail = logcat.Event{}
	m.follow, m.paused, m.complete = true, false, false
	m.captureStatus = history.StatusInterrupted
	m.cursor = 0
	m.status = ""
	m.simulatorPath = ""
}

func (m *model) applyCapture(msg captured) tea.Cmd {
	if msg.generation != m.generation {
		return nil
	}
	for _, event := range msg.events {
		m.store.Add(event)
	}
	if m.recording != nil && !m.recording.isStopped() && !m.recording.enqueue(msg.events) {
		m.problem = "History saving stopped; capture continues. Open history to inspect the saved prefix."
	}
	if len(msg.events) != 0 && !m.paused {
		m.recompute()
	}
	if msg.done {
		state := history.StatusCompleted
		if !m.offline() {
			state = history.StatusInterrupted
		}
		if msg.err != nil {
			state = history.StatusError
			if errors.Is(msg.err, context.Canceled) {
				state = history.StatusInterrupted
			}
		}
		m.captureStatus = state
		if m.recording != nil {
			m.recording.stop(state)
		}
		if m.stream != nil {
			m.stream.cancel()
			m.stream = nil
		}
		m.complete = true
		m.status = ""
		if msg.err != nil {
			m.problem = "Capture ended: " + msg.err.Error()
		} else if !m.offline() {
			m.problem = "Log stream ended. Select an app to reconnect."
		}
		return nil
	}
	if len(msg.events) > 0 && m.status == "Starting capture" {
		m.status = ""
	}
	if m.stream == nil {
		return nil
	}
	return readCapture(m.stream, m.generation)
}

func (m *model) recompute() {
	var current logcat.Event
	tracked := !m.follow && m.cursor >= 0 && m.cursor < len(m.visible)
	if tracked {
		current = m.visible[m.cursor]
	}

	events := m.frozen
	if !m.paused {
		events = m.store.Snapshot()
	}
	m.updateMatcher()
	clear(m.visible)
	m.visible = m.visible[:0]
	for _, event := range events {
		if m.matcher.Match(event) {
			m.visible = append(m.visible, event)
		}
	}
	if m.follow {
		m.cursor = max(0, len(m.visible)-1)
		return
	}
	if tracked {
		if index := slices.Index(m.visible, current); index >= 0 {
			m.cursor = index
			return
		}
	}
	m.cursor = min(m.cursor, max(0, len(m.visible)-1))
}

type filterState struct {
	query, tag, regex string
	priority          logcat.Priority
}

func (f filterState) compile() (logcat.Matcher, error) {
	return (logcat.Filter{Text: f.query, Tags: []string{f.tag}, Regex: f.regex, MinPriority: f.priority}).Compile()
}

func (m *model) updateMatcher() {
	saved := filterState{m.query, m.tag, m.regex, m.minPriority}
	draft := saved
	switch m.viewOverlay {
	case overlaySearch:
		draft.query = m.input
	case overlayTag:
		draft.tag = m.input
	case overlayRegex:
		draft.regex = m.input
	}
	if draft == m.filterDraft {
		return
	}
	m.filterDraft = draft
	matcher, err := draft.compile()
	m.filterProblem = ""
	if err != nil {
		m.filterProblem = err.Error()
		// Applied values were already validated, so a broken draft leaves the active filter usable.
		matcher, _ = saved.compile()
	}
	m.matcher = matcher
}

func (m *model) open(next overlay) {
	m.viewOverlay = next
	m.choice = 0
	m.input = ""
	switch next {
	case overlaySearch:
		m.input = m.query
	case overlayTag:
		m.input = m.tag
	case overlayRegex:
		m.input = m.regex
	}
}

func (m *model) move(offset int) {
	if len(m.visible) == 0 {
		return
	}
	m.follow = false
	m.cursor = min(len(m.visible)-1, max(0, m.cursor+offset))
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = max(1, msg.Width), max(1, msg.Height)
	case devicesLoaded:
		return m, m.applyDevices(msg)
	case appsLoaded:
		return m, m.applyApps(msg)
	case simulatorAppsLoaded:
		return m, m.applySimulatorApps(msg)
	case activityLoaded:
		return m, m.applyActivity(msg)
	case targetFinished:
		return m, m.applyTargetFinished(msg)
	case historyListed:
		return m, m.applyHistoryList(msg)
	case historyLoaded:
		return m, m.applyHistoryLoaded(msg)
	case recordingFinished:
		return m, m.applyRecordingFinished(msg)
	case captured:
		return m, m.applyCapture(msg)
	case exported:
		if msg.err != nil {
			m.problem = "Export logs: " + msg.err.Error()
		} else {
			m.status = fmt.Sprintf("Exported %d rows and metadata to %s", msg.count, msg.path)
		}
	case tea.PasteMsg:
		if m.canType() {
			m.appendInput(msg.Content)
		}
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			return m, m.scroll(-3)
		case tea.MouseWheelDown:
			return m, m.scroll(3)
		}
	case tea.MouseClickMsg:
		return m, m.click(msg.X, msg.Y)
	case tea.KeyPressMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func (m *model) canType() bool {
	return m.editingFilter() || m.viewOverlay == overlayDevices || m.viewOverlay == overlayApps || m.viewOverlay == overlayPalette || m.viewOverlay == overlayHistory
}

func (m *model) editingFilter() bool {
	return m.viewOverlay == overlaySearch || m.viewOverlay == overlayTag || m.viewOverlay == overlayRegex
}

func (m *model) appendInput(text string) {
	for _, r := range text {
		if len(m.input) >= 512 {
			break
		}
		if unicode.IsPrint(r) {
			m.input += string(r)
		}
	}
	m.inputChanged()
}

func (m *model) inputChanged() {
	m.choice = 0
	if m.editingFilter() {
		m.recompute()
	}
}

func (m *model) scroll(offset int) tea.Cmd {
	switch m.viewOverlay {
	case overlayNone:
		m.move(offset)
	case overlayDetail:
		m.detailOffset = min(max(0, len(m.detailLines())-m.detailRows()), max(0, m.detailOffset+offset))
	case overlayHelp:
		m.detailOffset = min(max(0, len(m.helpLines())-m.detailRows()), max(0, m.detailOffset+offset))
	case overlayDevices, overlayApps, overlayPalette, overlayHistory:
		m.choice = min(max(0, len(m.choices())-1), max(0, m.choice+offset))
	}
	return nil
}

func (m *model) key(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	if key == "esc" && m.lifecycleCancel != nil {
		m.lifecycleCancel()
		m.lifecycleCancel = nil
		m.lifecycleRequest++
		m.lifecycleStatus = ""
		m.status = "Stopped waiting; a launched virtual device may continue booting."
		return nil
	}
	if key == "ctrl+c" {
		return tea.Quit
	}
	if m.viewOverlay != overlayNone {
		return m.overlayKey(msg)
	}
	switch key {
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "pgup":
		m.move(-m.logRows())
	case "pgdown":
		m.move(m.logRows())
	case "home", "g":
		m.move(-len(m.visible))
	case "end", "G":
		return m.perform(actionFollow)
	case "enter":
		if len(m.visible) > 0 {
			m.detail, m.detailOffset = m.visible[m.cursor], 0
			m.open(overlayDetail)
		}
	case "/":
		return m.perform(actionSearch)
	case "t":
		return m.perform(actionTag)
	case "r":
		return m.perform(actionRegex)
	case "d":
		return m.perform(actionDevice)
	case "a":
		return m.perform(actionApp)
	case "w":
		return m.perform(actionWake)
	case "s":
		return m.perform(actionRecord)
	case "h":
		return m.perform(actionHistory)
	case "R":
		return m.perform(actionReconnect)
	case "l":
		return m.perform(actionSeverity)
	case "space":
		return m.perform(actionPause)
	case "e":
		return m.perform(actionExport)
	case "?":
		return m.perform(actionHelp)
	case ":", "ctrl+k":
		m.open(overlayPalette)
	case "q":
		return tea.Quit
	}
	return nil
}

func (m *model) overlayKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	if msg.Keystroke() == "shift+f" || msg.Keystroke() == "shift+F" {
		key = "F"
	}
	switch key {
	case "tab", "shift+tab":
		direction := 1
		if key == "shift+tab" {
			direction = -1
		}
		switch m.viewOverlay {
		case overlayApps:
			m.setAppView((m.appView + appViewMode(direction) + appViewCount) % appViewCount)
		case overlayDevices:
			m.setDeviceView((m.deviceView + deviceViewMode(direction) + deviceViewCount) % deviceViewCount)
		}
	case "F":
		switch m.viewOverlay {
		case overlayDevices:
			m.toggleDeviceFavorite()
		case overlayApps:
			m.toggleFavorite()
		default:
			if m.canType() {
				m.appendInput(msg.Text)
			}
		}
	case "alt+left", "ctrl+b":
		if m.viewOverlay == overlayApps {
			return m.openDevicePicker()
		}
	case "ctrl+r":
		switch m.viewOverlay {
		case overlayDevices:
			return m.discoverDevices(false)
		case overlayApps:
			return m.discoverApps(false)
		case overlayHistory:
			return m.listHistory()
		}
	case "esc":
		if m.viewOverlay == overlayHistory {
			m.historyRequest++
			m.loading = ""
		}
		if m.viewOverlay == overlayDevices || m.viewOverlay == overlayApps {
			m.discovery++
			m.loading = ""
			m.activityPending = false
		}
		if m.lifecycleCancel != nil {
			m.lifecycleCancel()
			m.lifecycleCancel = nil
			m.lifecycleRequest++
			m.lifecycleStatus = ""
			m.status = "Stopped waiting; a launched virtual device may continue booting."
		}
		filter := m.editingFilter()
		m.open(overlayNone)
		if filter {
			m.recompute()
		}
		return nil
	case "enter":
		return m.accept()
	case "up":
		return m.scroll(-1)
	case "down":
		return m.scroll(1)
	case "pgup":
		return m.scroll(-m.overlayPageRows())
	case "pgdown":
		return m.scroll(m.overlayPageRows())
	case "backspace":
		if m.canType() && m.input != "" {
			_, width := utf8.DecodeLastRuneInString(m.input)
			m.input = m.input[:len(m.input)-width]
			m.inputChanged()
		}
	case "ctrl+u":
		if m.canType() {
			m.input = ""
			m.inputChanged()
		}
	default:
		if m.canType() {
			m.appendInput(msg.Text)
		}
	}
	return nil
}

func (m *model) overlayPageRows() int {
	switch m.viewOverlay {
	case overlayDevices, overlayApps, overlayPalette, overlayHistory:
		return m.selectorViewport().rows
	case overlayDetail, overlayHelp:
		return m.detailRows()
	default:
		return 1
	}
}

func (m *model) accept() tea.Cmd {
	if m.editingFilter() {
		if m.filterProblem != "" {
			return nil
		}
		switch m.viewOverlay {
		case overlaySearch:
			m.query = m.input
		case overlayTag:
			m.tag = strings.TrimSpace(m.input)
		case overlayRegex:
			m.regex = m.input
		}
		m.open(overlayNone)
		m.recompute()
		return nil
	}
	if m.viewOverlay == overlayHelp || m.viewOverlay == overlayDetail {
		m.open(overlayNone)
		return nil
	}
	choices := m.choices()
	if m.choice >= len(choices) || (m.viewOverlay == overlayDevices || m.viewOverlay == overlayApps || m.viewOverlay == overlayHistory) && m.loading != "" {
		return nil
	}
	choice := choices[m.choice]
	switch m.viewOverlay {
	case overlayDevices:
		if len(m.targets) > 0 {
			return m.chooseTarget(m.targets[choice.index])
		}
		return m.selectDevice(m.devices[choice.index], false)
	case overlayApps:
		return m.selectApp(m.apps[choice.index])
	case overlayPalette:
		m.open(overlayNone)
		return m.perform(actions[choice.index].id)
	case overlayHistory:
		return m.loadHistory(m.historyEntries[choice.index].ID)
	}
	return nil
}

var levels = [...]logcat.Priority{"", logcat.Verbose, logcat.Debug, logcat.Info, logcat.Warn, logcat.Error, logcat.Fatal}

func (m *model) perform(command action) tea.Cmd {
	switch command {
	case actionDevice:
		return m.openDevicePicker()
	case actionWake:
		if !m.offline() && !m.isIOS() && m.device.Serial != "" {
			return m.runTargetAction(m.activeTargetID, true)
		}
		m.problem = "Choose a connected Android target to wake."
	case actionReconnect:
		return m.requestReconnect()
	case actionRecord:
		if m.replaying {
			m.problem = "This is a saved session; return to live capture to record."
			return nil
		}
		if m.recording != nil && !m.recording.isStopped() {
			m.recording.stop(history.StatusInterrupted)
			m.status = "Finishing saved session"
			return nil
		}
		return m.beginRecording(m.store.Snapshot(), m.store.Evicted())
	case actionHistory:
		return m.listHistory()
	case actionApp:
		if !m.replaying && m.options.File == "" {
			return m.openAppPicker()
		}
	case actionSearch:
		m.open(overlaySearch)
	case actionTag:
		m.open(overlayTag)
	case actionRegex:
		m.open(overlayRegex)
	case actionSeverity:
		m.minPriority = levels[(slices.Index(levels[:], m.minPriority)+1)%len(levels)]
		m.recompute()
	case actionPause:
		m.paused = !m.paused
		if m.paused {
			m.frozen = m.store.Snapshot()
			m.frozenEvicted = m.store.Evicted()
		} else {
			m.frozen = nil
			m.frozenEvicted = 0
		}
		m.recompute()
	case actionFollow:
		m.follow = true
		m.cursor = max(0, len(m.visible)-1)
	case actionExport:
		if len(m.visible) == 0 {
			m.status = "No matching rows to export"
			return nil
		}
		return m.exportSnapshot()
	case actionHelp:
		m.detailOffset = 0
		m.open(overlayHelp)
	case actionQuit:
		return tea.Quit
	}
	return nil
}
