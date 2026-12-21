package main

import (
	"maps"
	"testing"
)

func TestIsAutoSerial(t *testing.T) {
	cases := []struct {
		submitted string
		suggested string
		want      bool
	}{
		{"42", "42", true},   // exact match → auto
		{"42", "43", false},  // differing value → override
		{" 42 ", "42", true}, // whitespace differences that trim to equal → true
		{"42", " 42 ", true}, // whitespace on suggested side
		{"", "42", false},    // empty submitted vs non-empty suggested → false
		{"", "", true},       // both empty → true
	}
	for _, c := range cases {
		if got := isAutoSerial(c.submitted, c.suggested); got != c.want {
			t.Errorf("isAutoSerial(%q, %q) = %v, want %v", c.submitted, c.suggested, got, c.want)
		}
	}
}

func TestIsSafeQuery(t *testing.T) {
	cases := []struct {
		query string
		want  bool
	}{
		{"SELECT * FROM PN", true},
		{"  select id from forms  ", true}, // lowercase + leading space
		{"", false},
		{"DELETE FROM PN", false},
		{"SELECT set_config('default_transaction_read_only','off',false)", false}, // would defeat the read-only session
		{"SELECT pg_catalog.set_config('statement_timeout','0',false)", false},
		{"UPDATE PN SET x = 1", false},
		{"INSERT INTO PN VALUES (1)", false},
		{"SELECT 1; DROP TABLE PN", false},          // semicolon
		{"SELECT * FROM PN WHERE x = 1; --", false}, // trailing statement
		{"EXEC sp_who", false},
		{"WITH cte AS (SELECT 1) SELECT * FROM cte", false}, // must start with SELECT
		// word-boundary: column names containing keyword substrings must not be blocked
		{"SELECT created_at FROM log", true},
		{"SELECT updated_at FROM records", true},
		{"SELECT alternate FROM parts", true},
		// EXECUTE is still blocked
		{"SELECT EXECUTE sp_something", false},
		// SELECT-prefixed writes / admin / DoS must be rejected
		{"SELECT * INTO junk FROM parts", false},     // table-creating write
		{"SELECT 1 WAITFOR DELAY '00:00:10'", false}, // DoS
		{"SELECT * FROM parts MERGE x", false},
		{"SELECT 1; GRANT SELECT TO app", false},
		{"SELECT 1 DBCC CHECKDB", false},
		// file-read / remote-provider surface (#146) — needs neither EXEC nor ';'
		{"SELECT * FROM OPENROWSET(BULK 'secrets.txt', SINGLE_CLOB) AS x", false},
		{"SELECT * FROM OPENDATASOURCE('SQLNCLI', 'Data Source=evil').db.dbo.t", false},
		{"SELECT * FROM OPENQUERY(linked, 'SELECT 1')", false},
		{"SELECT pg_read_file('/etc/passwd')", false},
		{"SELECT pg_ls_dir('/')", false},
		{"SELECT pg_sleep(30)", false},
		// word-boundary: bulk_* column names must still pass
		{"SELECT bulk_order_delimiter FROM company", true},
	}
	for _, c := range cases {
		if got := isSafeQuery(c.query); got != c.want {
			t.Errorf("isSafeQuery(%q) = %v, want %v", c.query, got, c.want)
		}
	}
}

func TestParseQuerySpec(t *testing.T) {
	t.Run("name only", func(t *testing.T) {
		name, params := parseQuerySpec("query:operators")
		if name != "operators" {
			t.Errorf("name = %q, want operators", name)
		}
		if len(params) != 0 {
			t.Errorf("params = %v, want empty", params)
		}
	})

	t.Run("name with params", func(t *testing.T) {
		name, params := parseQuerySpec("query:lookup(@id=5,@type=cal)")
		if name != "lookup" {
			t.Errorf("name = %q, want lookup", name)
		}
		if params["id"] != "5" || params["type"] != "cal" {
			t.Errorf("params = %v, want {id:5 type:cal}", params)
		}
	})

	t.Run("without query prefix", func(t *testing.T) {
		name, params := parseQuerySpec("plain(@a=1)")
		if name != "plain" || params["a"] != "1" {
			t.Errorf("got name=%q params=%v", name, params)
		}
	})

	t.Run("whitespace trimmed", func(t *testing.T) {
		name, params := parseQuerySpec("query:bar( @x = 5 )")
		if name != "bar" || params["x"] != "5" {
			t.Errorf("got name=%q params=%v", name, params)
		}
	})

	t.Run("malformed param skipped", func(t *testing.T) {
		_, params := parseQuerySpec("query:foo(@a=1,@bogus)")
		if len(params) != 1 || params["a"] != "1" {
			t.Errorf("params = %v, want only {a:1}", params)
		}
	})

	t.Run("edge cases", func(t *testing.T) {
		for _, c := range []struct {
			spec string
			want map[string]string
		}{
			{"query:foo()", map[string]string{}},
			{"query:foo(@a=1", map[string]string{"a": "1"}},
			{"query:foo(@a=x=y)", map[string]string{"a": "x=y"}},
			{"query:foo((@a=1))", map[string]string{"a": "1"}},
			{"query:foo(@a=(1))", map[string]string{"a": "(1"}}, // Trim strips every outer paren
			{"query:foo( @a = 1 , @b=2 )", map[string]string{"a": "1", "b": "2"}},
			{"query:foo(=5)", map[string]string{"": "5"}},
		} {
			name, params := parseQuerySpec(c.spec)
			if name != "foo" || !maps.Equal(params, c.want) {
				t.Errorf("parseQuerySpec(%q) = %q %v, want foo %v", c.spec, name, params, c.want)
			}
		}
	})
}

func TestStepAppliesToRecord(t *testing.T) {
	cases := []struct {
		instrumentTypes, recordType string
		want                        bool
	}{
		{"", "anything", true}, // no filter
		{"A,B", "", true},      // no record type
		{"A,B", "b", true},     // case-insensitive match
		{" A , B ", "a", true}, // trimmed match
		{"A,B", "C", false},    // no match
		{"cal", "CAL", true},   // case fold
	}
	for _, c := range cases {
		if got := stepAppliesToRecord(c.instrumentTypes, c.recordType); got != c.want {
			t.Errorf("stepAppliesToRecord(%q, %q) = %v, want %v",
				c.instrumentTypes, c.recordType, got, c.want)
		}
	}
}

func TestStepVisibleOnRecord(t *testing.T) {
	cases := []struct {
		name      string
		archived  bool
		hasResult bool
		want      bool
	}{
		{"active step always shown", false, false, true},
		{"active step with result shown", false, true, true},
		{"archived step without result hidden", true, false, false},
		{"archived step with result shown", true, true, true},
	}
	for _, c := range cases {
		if got := stepVisibleOnRecord(c.archived, c.hasResult); got != c.want {
			t.Errorf("%s: stepVisibleOnRecord(%v, %v) = %v, want %v",
				c.name, c.archived, c.hasResult, got, c.want)
		}
	}
}


func TestImageResult(t *testing.T) {
	cases := []struct {
		val  string
		want bool
	}{
		{"SN-123_rID-4_tID-5", true},
		{"sn-1_rid-2_tid-3", true}, // case-insensitive
		{"SN-123", false},          // missing _RID-/_TID-
		{"SN-1_rID-2", false},      // missing _tID-
		{"report.pdf", false},
		{"", false},
		{"SN123_rID45_tID6_20260703_143022.png", true}, // new no-dash shape (#587)
		{"SN123_rID45_20260703_143022.png", false},     // missing _tID
		{"SNAPSHOT_RIDGE_TIDY", false},                 // free text containing bare "_RID"/"_TID" substrings, but no digits after them
	}
	for _, c := range cases {
		if got := imageResult(c.val); got != c.want {
			t.Errorf("imageResult(%q) = %v, want %v", c.val, got, c.want)
		}
	}
}
