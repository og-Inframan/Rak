package core

import (
	"github.com/og-inframan/rak/engine/spec"
)

// ImportSchema is the app's collections as an import maps a file's columns
// to them (RAK's data import): every field, whoever may write it, with what
// an import may give it.
type ImportSchema struct {
	App         string             `json:"app"`
	Collections []ImportCollection `json:"collections"`
}

// ImportCollection is a collection as an import fills it.
type ImportCollection struct {
	Name string `json:"name"`
	// Key is the field (or fields) a row is known by in the app's words:
	// an import upserts by it unless told another field.
	Key []string `json:"key"`
	// Profile says each row is a person's profile: a row needs their email
	// or phone, which they sign in with.
	Profile   bool          `json:"profile,omitempty"`
	Singleton bool          `json:"singleton,omitempty"`
	Fields    []ImportField `json:"fields"`
	// Flows are its flows: a row may be given its state.
	Flows      []ImportFlow `json:"flows"`
	Timestamps bool         `json:"timestamps,omitempty"`
}

// ImportField is a field as an import fills it.
type ImportField struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Required bool     `json:"required,omitempty"`
	Default  bool     `json:"default,omitempty"` // a create fills it where a row gives none
	Unique   bool     `json:"unique,omitempty"`
	Optional bool     `json:"optional,omitempty"`
	Values   []string `json:"values,omitempty"` // an enum's
	To       string   `json:"to,omitempty"`     // a ref's collection
	By       string   `json:"by,omitempty"`     // a ref's field the target may be named by
	Prefix   string   `json:"prefix,omitempty"` // a sequence's
	// Engine says a request never sends it (a sequence, random digits, a
	// snapshot, the owner, a user): the engine fills it where the row
	// gives none.
	Engine bool `json:"engine,omitempty"`
	// Owner says it holds whose row it is.
	Owner bool `json:"owner,omitempty"`
}

// ImportFlow is a flow: its states, the first a new row takes.
type ImportFlow struct {
	Name   string   `json:"name"`
	States []string `json:"states"`
}

// ImportSchema is the app's ImportSchema.
func (e *Engine) ImportSchema() ImportSchema {
	doc := ImportSchema{App: e.App.Name, Collections: []ImportCollection{}}
	for _, c := range e.App.Collections {
		if c == nil {
			continue
		}
		ic := ImportCollection{Name: c.Name, Key: c.Key, Profile: c.ProfileOf != "", Singleton: c.Singleton,
			Fields: []ImportField{}, Flows: []ImportFlow{}, Timestamps: c.Timestamps}
		if ic.Key == nil {
			ic.Key = []string{}
		}
		for _, f := range c.Fields {
			if f == nil {
				continue
			}
			ic.Fields = append(ic.Fields, ImportField{
				Name: f.Name, Type: f.Type, Required: f.Required, Default: f.Default != nil || (f.Type == spec.TypeSlug && f.From != ""),
				Unique: f.Unique, Optional: f.Optional, Values: f.Values, To: f.To, By: f.By, Prefix: f.Prefix,
				Engine: engineSet(c, f), Owner: c.Owner != nil && c.Owner.Field == f.Name,
			})
		}
		for _, fl := range c.Flows {
			states := fl.States
			if states == nil {
				states = []string{}
			}
			ic.Flows = append(ic.Flows, ImportFlow{Name: fl.Name, States: states})
		}
		doc.Collections = append(doc.Collections, ic)
	}
	return doc
}
