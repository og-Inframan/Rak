package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestDataImportsFromDraftToUndone(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "baker@example.com")
	pr := newProject(t, st, u, "Mithai Ghar")
	files := []DataImportFile{{Name: "customers", Data: []byte("gz1")}, {Name: "orders", Data: []byte("gz2")}}
	d, err := st.CreateDataImport(ctx, DataImport{ProjectID: pr.ID, UserID: u.ID, Files: json.RawMessage(`[{"name":"customers"}]`),
		Plan: json.RawMessage(`{"files":[]}`)}, files)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != ImportDraft || d.ProjectID != pr.ID || string(d.Files) != `[{"name": "customers"}]` {
		t.Fatalf("%+v", d)
	}
	got := must(st.DataImportFiles(ctx, d.ID))
	if len(got) != 2 || got[0].Name != "customers" || string(got[1].Data) != "gz2" {
		t.Fatalf("files %+v", got)
	}
	// A second upload replaces the draft.
	d2 := must(st.CreateDataImport(ctx, DataImport{ProjectID: pr.ID, UserID: u.ID}, files[:1]))
	if _, err := st.DataImport(ctx, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the earlier draft: %v", err)
	}
	if latest := must(st.LatestDataImport(ctx, pr.ID)); latest.ID != d2.ID {
		t.Fatalf("latest %s, want %s", latest.ID, d2.ID)
	}
	must(st.SaveDataImportPlan(ctx, d2.ID, json.RawMessage(`{"files":[{"file":"customers"}]}`)))
	d2 = must(st.StartDataImport(ctx, d2.ID, json.RawMessage(`{"files":[{"file":"customers","collection":"customers"}]}`)))
	if d2.Status != ImportQueued || d2.StartedAt == nil {
		t.Fatalf("started %+v", d2)
	}
	if _, err := st.SaveDataImportPlan(ctx, d2.ID, json.RawMessage(`{}`)); !errors.Is(err, ErrConflict) {
		t.Fatalf("a started import's plan changed: %v", err)
	}
	// While one runs, no other upload.
	if _, err := st.CreateDataImport(ctx, DataImport{ProjectID: pr.ID}, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("an upload while one runs: %v", err)
	}
	now := time.Now()
	c, ok, err := st.ClaimDataImport(ctx, now, now.Add(time.Minute))
	if err != nil || !ok || c.ID != d2.ID || c.Status != ImportRunning {
		t.Fatalf("claim %+v %v %v", c, ok, err)
	}
	// Held: nobody else takes it until the lease lapses.
	if _, ok, _ := st.ClaimDataImport(ctx, now, now.Add(time.Minute)); ok {
		t.Fatal("a held import was claimed again")
	}
	if _, ok, _ := st.ClaimDataImport(ctx, now.Add(2*time.Minute), now.Add(3*time.Minute)); !ok {
		t.Fatal("a lapsed lease was not taken over")
	}
	must0(t, st.ProgressDataImport(ctx, d2.ID, json.RawMessage(`{"files":[{"file":"customers","sent":2}]}`), now.Add(4*time.Minute)))
	done := must(st.FinishDataImport(ctx, d2.ID, ImportDone, json.RawMessage(`{"files":[{"file":"customers","sent":2,"made":2}]}`), ""))
	if done.Status != ImportDone || done.FinishedAt == nil {
		t.Fatalf("done %+v", done)
	}
	if files := must(st.DataImportFiles(ctx, d2.ID)); len(files) != 0 {
		t.Fatal("the files outlived the import")
	}
	if err := st.ProgressDataImport(ctx, d2.ID, nil, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("progress of a finished import: %v", err)
	}
	undoing := must(st.UndoDataImport(ctx, d2.ID))
	if undoing.Status != ImportUndoing {
		t.Fatalf("%+v", undoing)
	}
	if c, ok, _ := st.ClaimDataImport(ctx, now, now.Add(time.Minute)); !ok || c.Status != ImportUndoing {
		t.Fatalf("the undo was not claimed: %+v", c)
	}
	// An undo the app refused leaves the import done, saying why.
	back := must(st.FinishUndo(ctx, d2.ID, false, "1 order made since names customers it brought in."))
	if back.Status != ImportDone || back.UndoError == "" || back.Error != "" || back.UndoneAt != nil {
		t.Fatalf("%+v", back)
	}
	must(st.UndoDataImport(ctx, d2.ID))
	undone := must(st.FinishUndo(ctx, d2.ID, true, ""))
	if undone.Status != ImportUndone || undone.UndoneAt == nil || undone.UndoError != "" {
		t.Fatalf("%+v", undone)
	}
	if _, err := st.UndoDataImport(ctx, d2.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("undoing it twice: %v", err)
	}

	// An import that stopped part of the way is undone too, and an undo
	// refused leaves it failed, its own reason kept beside the undo's.
	d3 := must(st.CreateDataImport(ctx, DataImport{ProjectID: pr.ID, UserID: u.ID}, files[:1]))
	if _, err := st.UndoDataImport(ctx, d3.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("a draft undone: %v", err)
	}
	must(st.StartDataImport(ctx, d3.ID, json.RawMessage(`{}`)))
	if _, ok, _ := st.ClaimDataImport(ctx, now, now.Add(time.Minute)); !ok {
		t.Fatal("the third import was not claimed")
	}
	failed := must(st.FinishDataImport(ctx, d3.ID, ImportFailed, json.RawMessage(`{"files":[{"file":"customers","made":40}]}`),
		"Your app did not answer."))
	if failed.Status != ImportFailed || failed.Error == "" {
		t.Fatalf("failed %+v", failed)
	}
	if u := must(st.UndoDataImport(ctx, d3.ID)); u.Status != ImportUndoing || u.UndoFrom != ImportFailed {
		t.Fatalf("undoing a failed import %+v", u)
	}
	back = must(st.FinishUndo(ctx, d3.ID, false, "The app did not answer."))
	if back.Status != ImportFailed || back.Error != "Your app did not answer." || back.UndoError != "The app did not answer." {
		t.Fatalf("a failed import's undo refused %+v", back)
	}
	must(st.UndoDataImport(ctx, d3.ID))
	if undone := must(st.FinishUndo(ctx, d3.ID, true, "")); undone.Status != ImportUndone {
		t.Fatalf("%+v", undone)
	}
}
