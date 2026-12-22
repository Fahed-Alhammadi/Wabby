package manager

import (
	"context"
	"testing"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

func TestBuiltInProfilesBanLongerForRepeatOffenders(t *testing.T) {
	r := newRig(t)
	for id, want := range map[string]bool{"balanced": true, "strict": true} {
		p, err := loadRes[config.SecurityProfile](r.m, context.Background(), kindProfile, id)
		if err != nil || p.AutoBan == nil || p.AutoBan.Escalate != want {
			t.Errorf("%s: %+v %v", id, p, err)
		}
	}
	// A profile made by an older version has no such field: its bans stay as they were.
	r.login()
	id := r.create("profiles", map[string]any{"name": "Old", "waf": map[string]any{"mode": "off", "paranoiaLevel": 1, "inboundThreshold": 5, "bodyLimitBytes": 1 << 20, "oversizeAction": "skip"},
		"bots": map[string]any{"mode": "off"}, "geo": map[string]any{"mode": "off"}, "autoBan": map[string]any{"threshold": 5, "windowSec": 60, "banSec": 60}})
	p, err := loadRes[config.SecurityProfile](r.m, context.Background(), kindProfile, id)
	if err != nil || p.AutoBan == nil || p.AutoBan.Escalate {
		t.Errorf("a profile without the field: %+v %v", p, err)
	}
}
