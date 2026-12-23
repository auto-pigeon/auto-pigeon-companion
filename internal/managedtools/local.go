package managedtools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// A copy recognises the toolchains in its own build-tools (AUCOM #67).
//
// The state file is per user and names one installation per tool, while each
// unpacked copy of a release holds its own folder. So a copy started with no
// state asked to install what it already had, and one started after another
// copy replaced it. At start, and only for the folder nobody chose
// (Options.ImplicitRoot), an installation this folder already holds is taken
// into use when it passes every check an installation passes. Nothing is
// downloaded, no folder is written, and it is not a person's "yes" to any
// later install.
func (m *Manager) adoptLocal(ctx context.Context) []string {
	if !m.opts.ImplicitRoot || m.opts.Host == nil {
		return nil
	}
	m.workMu.Lock()
	defer m.workMu.Unlock()
	var out []string
	for _, tool := range Tools {
		if tool.Kind == KindApplication {
			continue
		}
		state, err := LoadState(m.opts.StatePath)
		if err != nil {
			return append(out, err.Error())
		}
		ts := state.Tool(tool.ID)
		toolDir := m.installer.toolDir(tool)
		if ts.Active != nil && within(toolDir, ts.Active.Dir) {
			continue // already this folder's, and reconcile judges it
		}
		for _, record := range m.localInstalls(tool, ts) {
			if err := m.opts.Host.Verify(ctx, tool, record); err != nil {
				m.opts.Logf("managed tools: %s is not used: %v", record.Dir, err)
				continue
			}
			line, err := m.takeLocal(tool, ts.Active, record)
			if err != nil {
				line = fmt.Sprintf("%s %s in %s was not taken into use: %v", tool.Title, record.Version, record.Dir, err)
			}
			out = append(out, line)
			break
		}
	}
	return out
}

// localInstalls are this folder's installations of tool that could be taken
// into use, newest first: recorded for exactly this path, for this tool and
// computer, every file as recorded, and a version this Companion would use.
// One older than the installation in use elsewhere is not offered: that would
// be a downgrade, and the ordinary replacement handles it.
func (m *Manager) localInstalls(tool Tool, ts *ToolState) []InstallRecord {
	toolDir, err := filepath.Abs(m.installer.toolDir(tool))
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(toolDir)
	if err != nil {
		return nil // nothing there
	}
	var records []InstallRecord
	for _, entry := range entries {
		// A link is not a folder of this copy, and a dot-folder is staging.
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		record, err := ReadInstall(filepath.Join(toolDir, entry.Name()))
		if err != nil {
			continue
		}
		if reason := m.localRefusal(tool, ts, record); reason != "" {
			m.opts.Logf("managed tools: %s is not used: %s", record.Dir, reason)
			continue
		}
		records = append(records, record)
	}
	sort.SliceStable(records, func(i, j int) bool { return m.newer(tool, records[i].Version, records[j].Version) })
	return records
}

// localRefusal says why an installation found on disk is not one to use.
func (m *Manager) localRefusal(tool Tool, ts *ToolState, record InstallRecord) string {
	if record.Tool != tool.ID || record.Repository != tool.Owner+"/"+tool.Repo || record.Target != m.Target() {
		return fmt.Sprintf("it records %s from %s for %s", record.Tool, record.Repository, record.Target)
	}
	if record.Prerelease && m.opts.Channel == ChannelStable {
		return "it is a prerelease and this Companion takes stable releases"
	}
	version, err := tool.Version(record.Version)
	if err != nil {
		return err.Error()
	}
	if baseline, err := tool.Version(tool.Baseline); err == nil && version.Compare(baseline) < 0 {
		return fmt.Sprintf("%s is older than %s, the oldest release this Companion was qualified with", record.Version, tool.Baseline)
	}
	if probe := m.opts.Probes[tool.ID]; probe != nil && !probe.Accepts(record.Banner) {
		return fmt.Sprintf("this Companion does not build with %q", record.Banner)
	}
	if known, ok := ts.knownBytes(record.Version); ok && known.SHA256 != record.ActualSHA256 {
		return "its archive is not the one already known for " + record.Version
	}
	if ts.Active != nil && m.newer(tool, ts.Active.Version, record.Version) {
		return fmt.Sprintf("%s in use elsewhere is newer", ts.Active.Version)
	}
	if err := VerifyFiles(record); err != nil {
		return strings.TrimPrefix(err.Error(), "managedtools: ")
	}
	return ""
}

// takeLocal binds and records a checked installation. Replacing one in use
// elsewhere is a switch like any other: it waits for work.
func (m *Manager) takeLocal(tool Tool, active *InstallRef, record InstallRecord) (string, error) {
	if active != nil {
		gate, err := m.switchGate(tool)
		if err != nil {
			return "", err
		}
		defer m.releaseGate(tool.ID)
		if busy := m.waitingFor(tool, gate, []string{active.Dir}); len(busy) > 0 {
			return fmt.Sprintf("%s %s in %s waits: %s", tool.Title, record.Version, record.Dir, strings.Join(busy, "; ")), nil
		}
	}
	if err := m.activate(tool, record, active != nil); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s %s is already in this Companion's build-tools folder and is used", tool.Title, record.Version), nil
}
