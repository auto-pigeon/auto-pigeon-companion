package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Issue #12 (NEW_1240): Build or Preview of a local `.apmap` made an
// `inputs-XXXX` directory in the builds folder — a copy of the APMap and the
// `.map` the converter wrote — and nothing ever removed it. Each stage now has
// one owner, the request that made it, and goes when its build has copied the
// inputs out (or its preview has answered, or its conversion failed).
//
// The converter here is a stub that writes the fixture `.map` and a conversion
// manifest, and that can be held inside one named conversion; the APMaps are
// synthetic local files in a task-owned folder.

// stageConverter is the fixture extractor plus the two things this test needs
// of it: a conversion manifest beside the `.map` (so there is something to
// keep), and a hold or a refusal for one named APMap.
type stageConverter struct {
	fixtureConverter
	gate    sync.Mutex
	hold    map[string]chan struct{}
	entered map[string]chan struct{}
	refuse  map[string]bool
}

func newStageConverter() *stageConverter {
	return &stageConverter{hold: map[string]chan struct{}{}, entered: map[string]chan struct{}{}, refuse: map[string]bool{}}
}

// holding makes the conversion of the APMap with this file name wait: entered
// is closed when it has started, and release lets it go on.
func (c *stageConverter) holding(name string) (entered <-chan struct{}, release func()) {
	c.gate.Lock()
	defer c.gate.Unlock()
	hold, in := make(chan struct{}), make(chan struct{})
	c.hold[name], c.entered[name] = hold, in
	var once sync.Once
	return in, func() { once.Do(func() { close(hold) }) }
}

func (c *stageConverter) refusing(name string) {
	c.gate.Lock()
	defer c.gate.Unlock()
	c.refuse[name] = true
}

func (c *stageConverter) Run(ctx context.Context, subcommand string, args ...string) ([]byte, error) {
	if subcommand != "convert" {
		return c.fixtureConverter.Run(ctx, subcommand, args...)
	}
	var input, output string
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--input":
			input = args[i+1]
		case "--output":
			output = args[i+1]
		}
	}
	name := filepath.Base(input)
	c.gate.Lock()
	hold, entered, refuse := c.hold[name], c.entered[name], c.refuse[name]
	c.gate.Unlock()
	if entered != nil {
		close(entered)
		select {
		case <-hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if refuse {
		return nil, errors.New("the converter would not convert " + name)
	}
	out, err := c.fixtureConverter.Run(ctx, subcommand, args...)
	if err != nil {
		return out, err
	}
	// The conversion manifest the real direction writes beside the `.map`, about
	// exactly these two files.
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	source, err := os.ReadFile(input)
	if err != nil {
		return nil, err
	}
	converted, err := os.ReadFile(filepath.Join(output, stem+".map"))
	if err != nil {
		return nil, err
	}
	digest := func(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
	raw, err := json.Marshal(map[string]any{
		"format": "fixture-conversion-manifest/1",
		"source": map[string]any{"sha256": digest(source)}, "output": map[string]any{"sha256": digest(converted)},
		"shaders": []any{}, "models": []any{}, "warnings": []any{},
	})
	if err != nil {
		return nil, err
	}
	return out, os.WriteFile(filepath.Join(output, stem+stageManifestSuffix), raw, 0o600)
}

// The suffix the converter's Quake III direction names its manifest with
// (internal/assetref, conversionManifestSuffix). Spelled out here so that if
// it changes this test fails on the missing kept manifest instead of quietly
// keeping nothing.
const stageManifestSuffix = ".q3map-manifest.json"

// stageMachine is a machine with the fixture pipeline and the stage converter.
func stageMachine(t *testing.T) (*machine, *stageConverter) {
	t.Helper()
	m := newMachine(t)
	// A build, unlike a preview, is refused until its toolchain is approved and
	// bound (NEW_310).
	m.approveAndBind("aucom.fixture.toolchain")
	converter := newStageConverter()
	m.server.runner = converter
	return m, converter
}

func (m *machine) worldText() string { return "{\n\"classname\" \"worldspawn\"\n}\n" }

// localAPMap writes a synthetic Quake 1 APMap in the machine's project folder
// whose converted `.map` is the given text.
func (m *machine) localAPMap(name, world string) string {
	m.t.Helper()
	raw, err := json.Marshal(map[string]any{"apmap_version": "1.5", "document_id": "fixture:" + name,
		"revision": 0, "game": "quake1", "entities": []any{}, "fixture_map": world})
	if err != nil {
		m.t.Fatal(err)
	}
	path := filepath.Join(m.content, name)
	writeFixtureFile(m.t, path, string(raw))
	return path
}

// stages is every conversion stage in the builds folder.
func (m *machine) stages() []string {
	m.t.Helper()
	entries, err := os.ReadDir(m.builds)
	if err != nil {
		m.t.Fatal(err)
	}
	var out []string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "inputs-") {
			out = append(out, filepath.Join(m.builds, entry.Name()))
		}
	}
	return out
}

func (m *machine) requireNoStage(where string) {
	m.t.Helper()
	if left := m.stages(); len(left) != 0 {
		m.t.Fatalf("%s: left %v behind", where, left)
	}
}

func stagedBuildRequest(path string) map[string]any {
	return map[string]any{"pipeline": "aucom.fixture.pipeline", "inputs": map[string]string{"source_map": path}}
}

// requireKeptInput is the part of the build that must outlive the stage: the
// copy of the converted map in the build's own directory, and the conversion
// manifest the runner copied beside it.
func (m *machine) requireKeptInput(manifest map[string]any) {
	m.t.Helper()
	inputs, _ := manifest["inputs"].([]any)
	if len(inputs) != 1 {
		m.t.Fatalf("the build recorded inputs %v", manifest["inputs"])
	}
	record, _ := inputs[0].(map[string]any)
	path, _ := record["path"].(string)
	if !strings.HasPrefix(path, m.builds+string(filepath.Separator)) || strings.Contains(path, "inputs-") {
		m.t.Fatalf("the input copy is %q, which is not in the build's own directory", path)
	}
	if _, err := os.Stat(path); err != nil {
		m.t.Fatalf("the input copy is gone: %v", err)
	}
	conversion, _ := record["conversion"].(map[string]any)
	kept, _ := conversion["manifest"].(map[string]any)
	keptPath, _ := kept["path"].(string)
	if keptPath == "" || strings.Contains(keptPath, "inputs-") || filepath.Dir(keptPath) != filepath.Dir(path) {
		m.t.Fatalf("the conversion manifest is recorded at %q, beside the input copy %q", keptPath, path)
	}
	if _, err := os.Stat(keptPath); err != nil {
		m.t.Fatalf("the kept conversion manifest is gone: %v", err)
	}
}

func (m *machine) mustManifest(id string) map[string]any {
	m.t.Helper()
	status, body := m.call(http.MethodGet, "/api/v1/build/runs/"+id, nil)
	if status != http.StatusOK {
		m.t.Fatalf("reading %s = %d", id, status)
	}
	manifest, _ := body["manifest"].(map[string]any)
	return manifest
}

func TestABuildOfALocalAPMapLeavesNoStageButKeepsItsInputAndManifest(t *testing.T) {
	m, converter := stageMachine(t)
	gate := filepath.Join(m.dir, "open-gate")
	apmap := m.localAPMap("one.apmap", heldWorld(gate))

	// While the compiler is held, the build has already staged its inputs: the
	// stage is gone before the build is over, not only after.
	id := m.startBuild(stagedBuildRequest(apmap))
	m.awaitCompiling(id)
	if converter.calls == 0 {
		t.Fatal("the build never converted the APMap, so there was no stage to remove")
	}
	m.requireNoStage("a build whose inputs are staged and whose compile is running")

	writeFixtureFile(t, gate, "")
	manifest := m.waitForBuild(id)
	if manifest["state"] != "succeeded" {
		t.Fatalf("the build ended %v: %v", manifest["state"], manifest)
	}
	m.requireNoStage("a finished build")
	m.requireKeptInput(manifest)
	if _, err := os.Stat(apmap); err != nil {
		t.Fatalf("the user's own APMap was touched: %v", err)
	}
	if entries, _ := os.ReadDir(m.content); len(entries) != 1 {
		t.Fatalf("something was written beside the user's APMap: %v", entries)
	}
}

func TestAPreviewOfALocalAPMapLeavesNoStage(t *testing.T) {
	m, converter := stageMachine(t)
	apmap := m.localAPMap("preview.apmap", m.worldText())
	status, body := m.call(http.MethodPost, "/api/v1/build/preview", stagedBuildRequest(apmap))
	if status != http.StatusOK {
		t.Fatalf("the preview = %d: %v", status, body)
	}
	if converter.calls == 0 {
		t.Fatal("the preview never converted the APMap, so there was no stage to remove")
	}
	m.requireNoStage("a preview")
	// And again: one preview after another leaves the same nothing.
	if status, body = m.call(http.MethodPost, "/api/v1/build/preview", stagedBuildRequest(apmap)); status != http.StatusOK {
		t.Fatalf("the second preview = %d: %v", status, body)
	}
	m.requireNoStage("two previews")
}

func TestAFailedConversionLeavesNoStage(t *testing.T) {
	m, converter := stageMachine(t)
	apmap := m.localAPMap("refused.apmap", m.worldText())
	converter.refusing("refused.apmap")

	status, body := m.call(http.MethodPost, "/api/v1/build/runs", stagedBuildRequest(apmap))
	if status == http.StatusAccepted {
		t.Fatalf("a refused conversion started a build: %v", body)
	}
	m.requireNoStage("a build whose conversion was refused")
	status, body = m.call(http.MethodPost, "/api/v1/build/preview", stagedBuildRequest(apmap))
	if status == http.StatusOK {
		t.Fatalf("a refused conversion previewed: %v", body)
	}
	m.requireNoStage("a preview whose conversion was refused")
	if _, err := os.Stat(apmap); err != nil {
		t.Fatalf("the user's own APMap was touched: %v", err)
	}
}

func TestABuildThatNeverStartsOrFailsToCompileLeavesNoStage(t *testing.T) {
	m, _ := stageMachine(t)

	// Refused after the inputs were resolved, before the build has a directory:
	// the handler's own early exit owns the stage.
	apmap := m.localAPMap("nopipeline.apmap", m.worldText())
	request := stagedBuildRequest(apmap)
	request["pipeline"] = "aucom.fixture.no-such-pipeline"
	if status, body := m.call(http.MethodPost, "/api/v1/build/runs", request); status == http.StatusAccepted {
		t.Fatalf("an unknown pipeline started: %v", body)
	}
	m.requireNoStage("a build refused before it had a directory")

	// A compile that fails: the stage went when the inputs were copied.
	failing := stagedBuildRequest(m.localAPMap("fails.apmap", m.worldText()))
	failing["options"] = map[string]map[string]string{"compile": {"fail": "true"}}
	manifest := m.waitForBuild(m.startBuild(failing))
	if manifest["state"] != "failed" {
		t.Fatalf("a failing compile ended %v", manifest["state"])
	}
	m.requireNoStage("a build whose compile failed")
	m.requireKeptInput(manifest)
}

func TestACancelledBuildLeavesNoStage(t *testing.T) {
	m, _ := stageMachine(t)
	gate := filepath.Join(m.dir, "cancel-gate")
	apmap := m.localAPMap("cancel.apmap", heldWorld(gate))

	id := m.startBuild(stagedBuildRequest(apmap))
	m.awaitCompiling(id)
	m.requireNoStage("a running build")
	if status, body := m.call(http.MethodPost, "/api/v1/build/runs/"+id+"/cancel", nil); status >= 300 {
		t.Fatalf("cancelling = %d: %v", status, body)
	}
	manifest := m.waitForBuild(id)
	if manifest["state"] == "succeeded" {
		t.Fatalf("a cancelled build succeeded: %v", manifest)
	}
	m.requireNoStage("a cancelled build")
}

// A stage belongs to the request that made it. While one build is converting
// its APMap, another build starts, runs and finishes, and the first one's stage
// is exactly as it was.
func TestAConcurrentBuildsStageSurvivesUntilItsOwnRequestEnds(t *testing.T) {
	m, converter := stageMachine(t)
	gateSlow := filepath.Join(m.dir, "slow-gate")
	slow := m.localAPMap("slow.apmap", heldWorld(gateSlow))
	quick := m.localAPMap("quick.apmap", m.worldText())
	entered, release := converter.holding("slow.apmap")
	t.Cleanup(release)

	type answer struct {
		status int
		body   map[string]any
	}
	slowAnswer := make(chan answer, 1)
	go func() {
		status, body := m.call(http.MethodPost, "/api/v1/build/runs", stagedBuildRequest(slow))
		slowAnswer <- answer{status, body}
	}()
	select {
	case <-entered:
	case <-time.After(30 * time.Second):
		t.Fatal("the first build never reached its conversion")
	}
	slowStage := m.stages()
	if len(slowStage) != 1 {
		t.Fatalf("one build converting, and the stages are %v", slowStage)
	}
	stagedCopy := filepath.Join(slowStage[0], "local-source_map", "slow.apmap")
	if _, err := os.Stat(stagedCopy); err != nil {
		t.Fatalf("the converting build's stage lost its APMap: %v", err)
	}

	// A second build, start to terminal state, while the first is mid-conversion.
	if manifest := m.waitForBuild(m.startBuild(stagedBuildRequest(quick))); manifest["state"] != "succeeded" {
		t.Fatalf("the second build ended %v", manifest["state"])
	}
	if left := m.stages(); len(left) != 1 || left[0] != slowStage[0] {
		t.Fatalf("after the second build ended the stages are %v, want only the first build's %v", left, slowStage)
	}
	if _, err := os.Stat(stagedCopy); err != nil {
		t.Fatalf("the second build's end removed the first build's stage: %v", err)
	}

	// The first build goes on, to the end, and its stage goes with it.
	release()
	var first answer
	select {
	case first = <-slowAnswer:
	case <-time.After(30 * time.Second):
		t.Fatal("the first build never answered")
	}
	if first.status != http.StatusAccepted {
		t.Fatalf("the first build = %d: %v", first.status, first.body)
	}
	firstID, _ := first.body["build"].(string)
	m.awaitCompiling(firstID)
	m.requireNoStage("the first build, staged and compiling")
	writeFixtureFile(t, gateSlow, "")
	if manifest := m.waitForBuild(firstID); manifest["state"] != "succeeded" {
		t.Fatalf("the first build ended %v", manifest["state"])
	}
	m.requireNoStage("both builds finished")
	m.requireKeptInput(m.mustManifest(firstID))
}

// The owner's release is the whole of the removal: it takes its own stage and
// nobody else's, twice is the same as once, and a stage somebody already took
// away is not a failure.
func TestAStagesReleaseRemovesOnlyItsOwnAndSurvivesBeingRepeated(t *testing.T) {
	m, _ := stageMachine(t)
	first := m.localAPMap("first.apmap", m.worldText())
	second := m.localAPMap("second.apmap", m.worldText())
	ctx := context.Background()
	resolve := func(path string) func() {
		inputs, _, conversions, _, release, err := m.server.resolveInputs(ctx, buildRequestBody{
			Pipeline: "aucom.fixture.pipeline", Inputs: map[string]string{"source_map": path}})
		if err != nil {
			t.Fatalf("resolving %s: %v", path, err)
		}
		if !strings.HasSuffix(inputs["source_map"], ".map") || conversions["source_map"].Game != "quake1" {
			t.Fatalf("resolved %v, %v", inputs, conversions)
		}
		return release
	}
	releaseFirst, releaseSecond := resolve(first), resolve(second)
	if stages := m.stages(); len(stages) != 2 {
		t.Fatalf("two requests, stages %v", stages)
	}

	releaseFirst()
	left := m.stages()
	if len(left) != 1 {
		t.Fatalf("releasing one stage left %v", left)
	}
	releaseFirst() // again: nothing, and the other stays
	if again := m.stages(); len(again) != 1 || again[0] != left[0] {
		t.Fatalf("a repeated release changed the stages to %v", again)
	}

	// Taken away from under its owner: releasing is still not a failure.
	if err := os.RemoveAll(left[0]); err != nil {
		t.Fatal(err)
	}
	releaseSecond()
	releaseSecond()
	m.requireNoStage("every owner released")

	// A request that needs no stage has nothing to release.
	plain := filepath.Join(m.content, "plain.map")
	writeFixtureFile(t, plain, m.worldText())
	_, _, _, _, release, err := m.server.resolveInputs(ctx, buildRequestBody{Inputs: map[string]string{"source_map": plain}})
	if err != nil {
		t.Fatal(err)
	}
	release()
	m.requireNoStage("a request with no APMap")
}

// resolveInputs makes the stage and then fails: the error path removes it too,
// and hands back something safe to call.
func TestAnInputRefusedAfterItsStageExistsRemovesTheStage(t *testing.T) {
	m, converter := stageMachine(t)
	apmap := m.localAPMap("late.apmap", m.worldText())
	converter.refusing("late.apmap")
	_, _, _, _, release, err := m.server.resolveInputs(context.Background(), buildRequestBody{
		Pipeline: "aucom.fixture.pipeline", Inputs: map[string]string{"source_map": apmap}})
	if err == nil {
		t.Fatal("a refused conversion resolved")
	}
	if release == nil {
		t.Fatal("an error returned no release, so a caller that releases unconditionally panics")
	}
	release()
	m.requireNoStage("a failed resolve")
}
