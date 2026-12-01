package mem

import (
	"context"

	"github.com/og-inframan/rak/engine/store"
)

// What imports wrote (store.Importing), kept with the transaction's tables:
// a transaction that fails keeps none of it.

// LogImported is store.Importing's: one record per import, collection, row
// and source, the first kept.
func (t *tx) LogImported(_ context.Context, r store.ImportedRow) error {
	for _, have := range t.imported {
		if have.Import == r.Import && have.Collection == r.Collection && have.ID == r.ID && have.Source == r.Source {
			return nil
		}
	}
	r.Before = cloneOrNil(r.Before)
	t.imported = append(t.imported, r)
	return nil
}

// ImportedRows is store.Importing's.
func (t *tx) ImportedRows(_ context.Context, importID string) ([]store.ImportedRow, error) {
	var out []store.ImportedRow
	for _, r := range t.imported {
		if r.Import == importID {
			r.Before = cloneOrNil(r.Before)
			out = append(out, r)
		}
	}
	return out, nil
}

// SourceRow is store.Importing's: the row written last for source.
func (t *tx) SourceRow(_ context.Context, importID, coll, source string) (string, error) {
	id := ""
	for _, r := range t.imported {
		if r.Import == importID && r.Collection == coll && r.Source == source && source != "" {
			id = r.ID
		}
	}
	return id, nil
}

// ForgetImport is store.Importing's.
func (t *tx) ForgetImport(_ context.Context, importID string) error {
	kept := t.imported[:0:0]
	for _, r := range t.imported {
		if r.Import != importID {
			kept = append(kept, r)
		}
	}
	t.imported = kept
	return nil
}

// AdvanceSequence is store.Importing's.
func (t *tx) AdvanceSequence(_ context.Context, name string, value int64) error {
	if v, ok := t.seqs[name]; !ok || v < value {
		t.seqs[name] = value
	}
	return nil
}

var _ store.Importing = (*tx)(nil)

func cloneOrNil(r store.Row) store.Row {
	if r == nil {
		return nil
	}
	return clone(r)
}
