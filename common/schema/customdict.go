// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package schema

// CustomDictLookup tells how to fill columns using a custom dictionary.
type CustomDictLookup struct {
	// Dictionary is the name of the custom dictionary.
	Dictionary string
	// Keys are the columns matched against the keys of the dictionary.
	Keys []ColumnKey
	// Attributes are the columns to fill, one for each attribute of the
	// dictionary.
	Attributes []ColumnKey
}

// CustomDictLookups returns the lookups to do in custom dictionaries.
func (schema *Schema) CustomDictLookups() []CustomDictLookup {
	return schema.customDictLookups
}

// CustomDictKeyKinds returns, for each key of the provided custom dictionary,
// the kind of the matched columns.
func (schema *Schema) CustomDictKeyKinds(name string) []ValueKind {
	return schema.customDictKeyKinds[name]
}
