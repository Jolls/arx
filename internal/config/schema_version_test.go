package config

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestCheckSchemaVersion(t *testing.T) {
	get := func(val string, err error) func(context.Context, string) (string, error) {
		return func(_ context.Context, key string) (string, error) {
			if key != "schema_version" {
				t.Errorf("read key %q, want schema_version", key)
			}
			return val, err
		}
	}

	mismatch, err := CheckSchemaVersion(context.Background(), get(ExpectedSchemaVersion, nil))
	if mismatch != "" || err != nil {
		t.Errorf("matching version: mismatch=%q err=%q", mismatch, err)
	}

	mismatch, err = CheckSchemaVersion(context.Background(), get("0", nil))
	if err != nil || !strings.HasPrefix(mismatch, "DB schema v0, app expects v") {
		t.Errorf("old version: mismatch=%q err=%q", mismatch, err)
	}

	mismatch, err = CheckSchemaVersion(context.Background(), get("", errors.New("boom")))
	if mismatch != "" || err == nil || err.Error() != "boom" {
		t.Errorf("read error: mismatch=%q err=%q", mismatch, err)
	}
}
