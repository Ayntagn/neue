package formats

import (
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/policies/core"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
)

func TestFormatCommandsAndMarkShortcuts(t *testing.T) {
	prog, err := policy.Compile(policy.Manifest{
		Profile: profile.Profile,
		Enabled: []*policy.Policy{core.Policy, Policy},
		Strict:  true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	wantKeys := map[vocab.CommandID]string{
		"formats.strike":    "primary+shift+x",
		"formats.highlight": "primary+shift+h",
		"formats.wavy":      "primary+shift+u",
	}
	for id, wantKey := range wantKeys {
		cmd, ok := prog.Command(id)
		if !ok {
			t.Fatalf("command %q not registered", id)
		}
		if cmd.Key != wantKey {
			t.Errorf("command %q key = %q, want %q", id, cmd.Key, wantKey)
		}
	}

	snap, err := profile.EmptyPage(1, 5, doc.NewInterner())
	if err != nil {
		t.Fatal(err)
	}
	e := engine.New(snap, prog, engine.Options{})
	e.OpenView(1)
	now := time.Unix(10, 0)
	do := func(in vocab.Intent) {
		t.Helper()
		now = now.Add(time.Second)
		if _, err := e.Do(1, vocab.Input{Intent: in, At: now}); err != nil {
			t.Fatal(err)
		}
	}

	for _, r := range "hello world" {
		do(vocab.Type{Text: string(r)})
	}
	ref, _ := vocab.FirstTextSlot(e.Snapshot().Root())
	do(vocab.Place{Stop: doc.CaretAt(doc.At(ref, 0))})
	do(vocab.Place{Stop: doc.CaretAt(doc.At(ref, 5)), Extend: true})

	// Toggle highlight and wavy on "hello".
	do(vocab.Command{ID: "formats.highlight"})
	do(vocab.Command{ID: "formats.wavy"})

	content := e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content()
	ms := content.MarksAt(2)
	if ms == nil || !ms.Has(profile.MarkHighlight) || !ms.Has(profile.MarkWavy) {
		t.Fatalf("marks at 2 = %v, want MarkHighlight + MarkWavy", ms)
	}

	// Toggling wavy again removes only MarkWavy.
	do(vocab.Command{ID: "formats.wavy"})
	content = e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content()
	ms = content.MarksAt(2)
	if ms == nil || !ms.Has(profile.MarkHighlight) || ms.Has(profile.MarkWavy) {
		t.Fatalf("marks after wavy toggle off = %v, want MarkHighlight only", ms)
	}
}
