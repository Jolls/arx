package db

// MapRows converts each row with f. Use it where a domain type can't simply be an alias of the
// generated row (it has methods, or it is shared by sibling queries whose generated rows are
// distinct types), so the copy loop is written once.
func MapRows[F, T any](rows []F, f func(F) T) []T {
	out := make([]T, len(rows))
	for i, r := range rows {
		out[i] = f(r)
	}
	return out
}
