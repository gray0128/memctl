package vault

import (
	"strings"
	"testing"

	"github.com/gray0128/memctl/internal/memerr"
)

func TestCheckFactLength(t *testing.T) {
	tests := []struct {
		name     string
		lenBytes int
		kind     string
		wantWarn bool
		wantErr  memerr.Code
	}{
		{name: "state at 600", lenBytes: 600, kind: KindState},
		{name: "state at 601 warns", lenBytes: 601, kind: KindState, wantWarn: true},
		{name: "state at 1200 warns", lenBytes: 1200, kind: KindState, wantWarn: true},
		{name: "state at 1201 fails", lenBytes: 1201, kind: KindState, wantErr: memerr.LimitExceeded},
		{name: "procedural at 601 warns", lenBytes: 601, kind: KindProcedural, wantWarn: true},
		{name: "procedural at 1201 fails", lenBytes: 1201, kind: KindProcedural, wantErr: memerr.LimitExceeded},
		{name: "empty kind at 601 warns", lenBytes: 601, kind: "", wantWarn: true},
		{name: "empty kind at 1201 fails", lenBytes: 1201, kind: "", wantErr: memerr.LimitExceeded},
		{name: "event at 600 ok", lenBytes: 600, kind: KindEvent},
		{name: "event at 601 fails", lenBytes: 601, kind: KindEvent, wantErr: memerr.LimitExceeded},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			warn, err := CheckFactLength(strings.Repeat("a", tc.lenBytes), tc.kind)
			if tc.wantErr != "" {
				contractErr, ok := memerr.As(err)
				if !ok || contractErr.Code != tc.wantErr {
					t.Fatalf("err = %v, want code %s", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if tc.wantWarn && !strings.Contains(warn, "detailLines") {
				t.Fatalf("warn = %q, want warning mentioning detailLines", warn)
			}
			if !tc.wantWarn && warn != "" {
				t.Fatalf("unexpected warn = %q", warn)
			}
		})
	}
}
