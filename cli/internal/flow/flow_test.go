package flow

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

var update = flag.Bool("update", false, "write the stored drawings again")

func TestDraw(t *testing.T) {
	http := []cactus.Entry{{Kind: "http"}}
	for name, f := range map[string]cactus.FunctionDetail{
		"plain": {Name: "hello", Entries: http, Routes: []string{"GET /hello"}, Middlewares: []string{}},
		"full": {Name: "orders", Entries: http, Routes: []string{"GET /orders/{id}", "POST /orders"}, Visibility: []string{"project", "web/*"}, Warm: 2, Return: "Order",
			Resources: cactus.Resources{Memory: "256Mi", Timeout: "10s", MaxConcurrency: 5}, Auth: "check_token", Cache: "5m", Vary: []string{"Accept"},
			Middlewares: []string{"log_request", "load_user", "load_cart"}, MiddlewareGroups: [][]string{{"load_user", "load_cart"}},
			Args: []cactus.Param{{Name: "id", Type: "string", Required: true}, {Name: "expand", Type: "bool"}}},
		"runs": {Name: "send", Entries: []cactus.Entry{{Kind: "queue", Params: map[string]string{"name": "mail"}}, {Kind: "cron", Params: map[string]string{"schedule": "0 3 * * *"}}},
			Visibility: []string{"private"}, Middlewares: []string{}, Retries: new(5), OnError: []cactus.Entry{{Kind: "queue", Params: map[string]string{"name": "alerts"}}}},
		"workflow": {Name: "order", Entries: http, Routes: []string{"POST /order"}, Visibility: []string{"project"}, Middlewares: []string{}, OnError: []cactus.Entry{{Kind: "queue", Params: map[string]string{"name": "alerts"}}},
			Workflow: &cactus.Workflow{Steps: []cactus.WorkflowStep{{Name: "charge", Call: "charge"}, {Name: "ship", Call: "ship", After: []string{"charge"}, If: "input.amount > 1000", OnError: "refund"}, {Name: "refund", Call: "refund"}}}},
		"websocket": {Name: "chat", Entries: []cactus.Entry{{Kind: "websocket"}}, Routes: []string{"WEBSOCKET /chat"}, Auth: "who", Middlewares: []string{}},
		"stateful":  {Name: "game", Entries: []cactus.Entry{{Kind: "websocket"}}, Routes: []string{"WEBSOCKET /game"}, Stateful: true, Middlewares: []string{}},
	} {
		var calls []string
		if name == "full" {
			calls = []string{"stock", "users"}
		}
		steps := Of(f, calls)
		lines, at := Draw(steps, 76, Style{})
		got := strings.Join(lines, "\n") + "\n"
		file := filepath.Join("testdata", name+".txt")
		if *update {
			_ = os.MkdirAll("testdata", 0o755)
			if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if want, _ := os.ReadFile(file); got != strings.ReplaceAll(string(want), "\r\n", "\n") {
			t.Errorf("%s:\n%s", name, got)
		}
		for i, n := range at {
			if !strings.Contains(lines[n], steps[i].Name) {
				t.Errorf("%s: step %d is not at line %d", name, i, n)
			}
		}
		for _, width := range []int{40, 60, 120} {
			narrow, _ := Draw(steps, width, Style{Note: func(int) string { return "12ms" }, Step: func(_ int, s string) string { return "\x1b[1m" + s + "\x1b[m" }})
			for _, l := range narrow {
				if ansi.StringWidth(l) > width {
					t.Errorf("%s: %q is wider than %d", name, l, width)
				}
			}
		}
	}
}
