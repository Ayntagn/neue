package ui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

const documentAutoSaveDelay = 15 * time.Second // EV-UI-255

type workspaceAutoSave struct {
	draft     *editor.Buffer
	version   uint64
	due       time.Time
	pending   *workspaceSaveJob
	needsSave bool // The saved snapshot is older than the current draft.
	immediate bool // Queue the first follow-up as soon as the preceding job completes.
	problem   string
}

type workspaceSaveRequest struct {
	vault    *workspace.Vault
	previous workspace.Document
}

type workspaceSaveResult struct {
	document   workspace.Document
	err        error
	historyErr error
}

// Closing done publishes result without waiting for the UI event loop.
type workspaceSaveJob struct {
	request workspaceSaveRequest
	draft   *editor.Buffer
	version uint64
	done    chan struct{}
	result  workspaceSaveResult
}

// Compare a newer snapshot only until it differs from the committed bytes.
// WriteTo also accounts for the buffer's original line endings.
func snapshotMatchesSavedText(snapshot editor.Snapshot, text string) bool {
	if snapshot.Len() > len(text) {
		return false
	}
	match := savedTextComparison{remaining: text}
	_, err := snapshot.WriteTo(&match)
	return err == nil && match.remaining == ""
}

type savedTextComparison struct{ remaining string }

var errDifferentSavedText = errors.New("snapshot differs from saved text")

func (m *savedTextComparison) WriteString(text string) (int, error) {
	if !strings.HasPrefix(m.remaining, text) {
		return 0, errDifferentSavedText
	}
	m.remaining = m.remaining[len(text):]
	return len(text), nil
}

func (m *savedTextComparison) Write(data []byte) (int, error) {
	return m.WriteString(string(data))
}

func (r workspaceSaveRequest) writeSnapshot(snapshot editor.Snapshot) workspaceSaveResult {
	var output strings.Builder
	output.Grow(snapshot.Len())
	if _, err := snapshot.WriteTo(&output); err != nil {
		return workspaceSaveResult{err: fmt.Errorf("could not read the edited text: %w", err)}
	}
	return r.writeText(output.String())
}

func (r workspaceSaveRequest) writeText(text string) workspaceSaveResult {
	if r.vault == nil {
		return workspaceSaveResult{err: errors.New("choose a Vault folder")}
	}
	var history workspace.VersionHistory
	var historyErr error
	if !r.previous.NeedsRecreation() && workspace.CanBrowseVaultVersions(r.previous.Path) && r.previous.Text != text {
		history, historyErr = workspaceVersionHistory()
	}
	doc, err, recordErr := r.vault.SaveDocumentWithHistory(r.previous, text, history)
	return workspaceSaveResult{document: doc, err: err, historyErr: errors.Join(historyErr, recordErr)}
}

func (app *workspaceWindow) observeAutoSave(c *mygoui.Context) {
	now := c.Now()
	for _, tab := range app.tabs {
		state := &tab.autoSave
		if job := state.pending; job != nil {
			select {
			case <-job.done:
				app.finishAutoSave(tab, job)
			default:
			}
		}
		if !app.canAutoSave(tab) {
			continue
		}
		version := tab.draft.Version()
		if state.draft != tab.draft || state.version != version {
			state.draft, state.version = tab.draft, version
			state.due = time.Time{}
			if tab.dirty() {
				state.due = now.Add(documentAutoSaveDelay)
			}
		}
		if state.pending != nil || state.due.IsZero() && !state.immediate {
			continue
		}
		if remaining := state.due.Sub(now); !state.immediate && remaining > 0 {
			c.After(remaining)
			continue
		}
		// On modal dismissal the next frame can process an existing deadline.
		if app.modalOpen || app.closeConfirmed {
			continue
		}
		app.queueAutoSave(tab)
	}
}

func (app *workspaceWindow) saveRequest(tab *workspaceTab) workspaceSaveRequest {
	vault := tab.storage
	if vault == nil {
		vault = app.vault
	}
	return workspaceSaveRequest{vault: vault, previous: tab.document}
}

func (app *workspaceWindow) queueAutoSave(tab *workspaceTab) {
	draft := tab.draft
	snapshot := draft.Snapshot()
	job := &workspaceSaveJob{request: app.saveRequest(tab), draft: draft, version: snapshot.Version(), done: make(chan struct{})}
	state := &tab.autoSave
	state.draft, state.version = draft, job.version
	state.pending, state.due, state.immediate = job, time.Time{}, false
	win := app.win
	go func() {
		job.result = job.request.writeSnapshot(snapshot)
		close(job.done)
		if win != nil {
			win.Update(func() { app.finishAutoSave(tab, job) })
		}
	}()
}

func (app *workspaceWindow) finishAutoSave(tab *workspaceTab, job *workspaceSaveJob) {
	state := &tab.autoSave
	if state.pending != job {
		return
	}
	state.pending = nil
	if tab.draft != job.draft || app.saveRequest(tab) != job.request {
		return
	}
	result := job.result
	if result.err != nil {
		state.problem = fmt.Sprintf("Could not save %q. %v", tab.document.Path, result.err)
		app.problem = state.problem
		return
	}
	if state.problem != "" && app.problem == state.problem {
		app.problem = ""
	}
	state.problem = ""
	if tab == app.workspaceTab {
		app.wys.sync(app)
	}
	app.publishTabSave(tab, job.request, result, job.version)
}

func (app *workspaceWindow) waitForTabSave(tab *workspaceTab) {
	if job := tab.autoSave.pending; job != nil {
		<-job.done
		app.finishAutoSave(tab, job)
	}
}

func (app *workspaceWindow) waitForTabSaves(tabs []*workspaceTab) {
	for _, tab := range tabs {
		app.waitForTabSave(tab)
	}
}

func (app *workspaceWindow) canAutoSave(tab *workspaceTab) bool {
	return tab.draft != nil && !tab.inspection && workspace.IsMarkdownPath(tab.document.Path) &&
		!tab.document.NeedsRecreation() && (tab.storage != nil || app.vault != nil)
}
