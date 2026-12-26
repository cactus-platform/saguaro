package command

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseEnv(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"A=1\nB = two words \n", `A="1" B="two words"`},
		{"# note\n\n  export A=1 # why\nexported=2", `A="1" exported="2"`},
		{"URL=http://x/#a\nEMPTY=\nNOTE= # nothing", `URL="http://x/#a" EMPTY="" NOTE=""`},
		{`A="a \"b\" \n $C" # x` + "\n" + `B='\n "$C"'`, `A="a \"b\" \n $C" B="\\n \"$C\""`},
		{"KEY=\"-----BEGIN\nabc=\n-----END\"\r\nB=1", `KEY="-----BEGIN\nabc=\n-----END" B="1"`},
		{"\ufeffA=1\r\nA=2", `A="2"`},
		{"A=x=y", `A="x=y"`},
	} {
		vars, err := parseEnv(c.text)
		var got []string
		for _, v := range vars {
			got = append(got, fmt.Sprintf("%s=%q", v.Name, v.Value))
		}
		if err != nil || strings.Join(got, " ") != c.want {
			t.Errorf("%q: %s, %v", c.text, strings.Join(got, " "), err)
		}
	}
	for text, want := range map[string]string{
		"A=1\nhunter2":           "line 2 is",
		"A=\"1\n2\"\nB='hunter2": "line 3: the quote of B",
		"A='x' hunter2":          "text after the quoted value of A",
		"export A B=hunter2":     "line 1 is",
	} {
		if _, err := parseEnv(text); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: %v", text, err)
		}
	}
}
