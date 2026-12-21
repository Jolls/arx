package db

import (
	"strconv"
	"strings"
)

func isParamNameByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// skipQuoted returns the end of the '...' or "..." span starting at q[i]
// (a doubled quote is an escape), or len(q) when unterminated.
func skipQuoted(q string, i int) int {
	c := q[i]
	for e := i + 1; e < len(q); e++ {
		if q[e] == c {
			if e+1 < len(q) && q[e+1] == c {
				e++
				continue
			}
			return e + 1
		}
	}
	return len(q)
}

// skipLineComment returns the index of the newline ending the -- comment at
// q[i] (the newline itself is not skipped), or len(q).
func skipLineComment(q string, i int) int {
	if nl := strings.IndexByte(q[i:], '\n'); nl >= 0 {
		return i + nl
	}
	return len(q)
}

// skipBlockComment returns the end of the /* */ comment at q[i], or len(q)
// when unterminated.
func skipBlockComment(q string, i int) int {
	if cl := strings.Index(q[i+2:], "*/"); cl >= 0 {
		return i + 2 + cl + 2
	}
	return len(q)
}

// paramEnd returns the end of the parameter name starting at q[from].
func paramEnd(q string, from int) int {
	for from < len(q) && isParamNameByte(q[from]) {
		from++
	}
	return from
}

// scanNamedParams calls fn for each @name token in query outside '...' string
// literals, "..." quoted identifiers, -- and /* */ comments, and @@name tokens;
// fn returns the replacement text. Postgres $tag$ dollar-quoting is not
// recognized (#28).
func scanNamedParams(query string, fn func(name string) string) string {
	var sb strings.Builder
	for i := 0; i < len(query); {
		c := query[i]
		end := i + 1
		switch {
		case c == '\'' || c == '"':
			end = skipQuoted(query, i)
		case c == '-' && strings.HasPrefix(query[i:], "--"):
			end = skipLineComment(query, i)
		case c == '/' && strings.HasPrefix(query[i:], "/*"):
			end = skipBlockComment(query, i)
		case strings.HasPrefix(query[i:], "@@"):
			end = paramEnd(query, i+2) // written through unchanged
		case c == '@':
			if end = paramEnd(query, i+1); end > i+1 {
				sb.WriteString(fn(query[i+1 : end]))
				i = end
				continue
			}
		}
		sb.WriteString(query[i:end])
		i = end
	}
	return sb.String()
}

// NamedParamRefs returns the distinct @name tokens in query (per
// scanNamedParams' rules), in order of first appearance.
func NamedParamRefs(query string) []string {
	var names []string
	seen := map[string]bool{}
	scanNamedParams(query, func(name string) string {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
		return ""
	})
	return names
}

// RewriteNamedParams rewrites @name placeholder tokens in query (stored
// named-query SQL text) to $<position> per each name's index in orderedNames —
// the distinct param names in the exact order the caller will bind args in —
// since Postgres has no @name placeholder syntax and binds positionally. A name
// with no entry in orderedNames is left as literal @name text, so a stale or
// renamed param still fails instead of silently matching.
func RewriteNamedParams(query string, orderedNames []string) string {
	pos := make(map[string]int, len(orderedNames))
	for i, name := range orderedNames {
		pos[name] = i + 1
	}
	return scanNamedParams(query, func(name string) string {
		if p, ok := pos[name]; ok {
			return "$" + strconv.Itoa(p)
		}
		return "@" + name
	})
}
