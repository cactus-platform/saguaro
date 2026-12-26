package command

import (
	"bytes"
	"strings"
	"testing"
)

func TestUIIsRefused(t *testing.T) {
	for _, c := range []struct {
		args string
		code int
		want string
	}{
		{"ui", 1, "needs a terminal"},
		{"ui --platform shop", 2, "--platform goes without a project"},
		{"ui --env dev", 2, "--env goes with a project"},
		{"ui a b", 2, "see: cactus ui --help"},
	} {
		var out, err bytes.Buffer
		a := testApp(t, &out, &err, strings.NewReader(""), nil)
		if code := a.Run(t.Context(), strings.Fields(c.args)); code != c.code || !strings.Contains(err.String(), c.want) || out.Len() > 0 {
			t.Errorf("%s: %d %s%s", c.args, code, out.String(), err.String())
		}
	}
}
