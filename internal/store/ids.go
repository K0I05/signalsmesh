package store

import "github.com/jackc/pgx/v5/pgtype"

// noID is an ID that no row has.
const noID = "00000000-0000-0000-0000-000000000000"

// uid returns id for use as a uuid parameter, or an ID that matches nothing
// when it is not a UUID. IDs come from URLs, and an unknown one is "not
// found", not an error. Comparing the column as text would also do that, but
// could not use its index.
func uid(id string) string {
	var u pgtype.UUID
	if u.Scan(id) != nil || !u.Valid {
		return noID
	}
	return id
}

// uids is uid for a list; nil stays nil.
func uids(ids []string) []string {
	if ids == nil {
		return nil
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = uid(id)
	}
	return out
}
