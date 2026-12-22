package gmweb

import (
	"strings"
	"testing"
)

func TestAutomationExemptOps(t *testing.T) {
	f := newFixture(t)
	if got := runOp(t, f, testGM, "set_automation_exempt", `{"accountid":3,"features":["heals"],"exempt":true}`); !strings.HasPrefix(got, "error") {
		t.Errorf("a GM who is no admin exempted: %s", got)
	}
	for _, bad := range []string{`{"accountid":3,"features":[],"exempt":true}`, `{"accountid":3,"features":["everything"],"exempt":true}`, `{"accountid":99,"features":["heals"],"exempt":true}`} {
		if got := runOp(t, f, testAdmin, "set_automation_exempt", bad); !strings.HasPrefix(got, "error") {
			t.Errorf("%s: %s", bad, got)
		}
	}
	runOp(t, f, testAdmin, "set_automation_exempt", `{"accountid":3,"features":["heals","macro_repeat"],"exempt":true,"note":"petition 12"}`)
	runOp(t, f, testAdmin, "set_automation_exempt", `{"accountid":3,"features":["macro_repeat"],"exempt":false}`)
	got := runOp(t, f, testGM, "automation_exemptions", `{}`)
	if !strings.Contains(got, `"by":"boss"`) || !strings.Contains(got, `"feature":"heals","note":"petition 12"`) || strings.Contains(got, `"feature":"macro_repeat"`) || !strings.Contains(got, `"limits_on":false`) {
		t.Errorf("the exemptions: %s", got)
	}
}
