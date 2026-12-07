package lsp

import (
	"strings"
	"testing"

	"fh2mp/internal/diag"
)

// A call with no handler and no _Results: the game's void calls (the schema has their _Parameters; testdata/xls.json has
// ForzaWebServicesOnlineProfileUpdateAll_Parameters and no _Results for it) are DEBUG, a call the schema does not know at all stays WARN.
func TestNoSchemaLine(t *testing.T) {
	level, msg := noSchemaLine("Forza.WebServices.OnlineProfile, Forza.WebServices", "UpdateAll", true)
	if level != diag.Debug || !strings.Contains(msg, "UpdateAll has no results in the schema") {
		t.Errorf("void call: %d %q", level, msg)
	}
	level, msg = noSchemaLine("Forza.WebServices.Nothing, Forza.WebServices", "Invented", false)
	if level != diag.Warn || !strings.Contains(msg, "no schema for Forza.WebServices.Nothing, Forza.WebServices Invented") {
		t.Errorf("unknown call: %d %q", level, msg)
	}
}
