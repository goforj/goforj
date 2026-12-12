package queueview

import (
	"context"
	"encoding/json"
	"testing"

	"goforj.dev/lighthouse"
	"goforj.dev/project/resource"
	"goforj.dev/queue"
)

type testQueues []resource.Queue[*queue.Queue]

// Default selects the first fixture as the legacy connection.
func (m testQueues) Default() *queue.Queue { return m[0].Queue }

// Instances supplies two drivers with an identical physical queue name.
func (m testQueues) Instances() []resource.Queue[*queue.Queue] { return m }

// TestNamedCommands verifies resource selection before dispatch, including stale driver selections.
func TestNamedCommands(t *testing.T) {
	ctx := context.Background()
	first, err := queue.NewSync()
	if err != nil {
		t.Fatal(err)
	}
	defer first.Shutdown(ctx)
	second, err := queue.NewWorkerpool()
	if err != nil {
		t.Fatal(err)
	}
	defer second.Shutdown(ctx)
	m := testQueues{{Name: "default", Queue: first, IsDefault: true}, {Name: "mail", Queue: second, Workers: 3}, {Name: "missing"}}
	i := newInventory(ctx, m)
	if len(i.list) != 2 || i.list[1].Workers != 3 || i.list[1].Driver != second.Driver() || !i.list[0].Default {
		t.Fatal(i.list)
	}
	run := func(name string, driver queue.Driver, operation string) error {
		raw, err := json.Marshal(map[string]any{"resource": name, "driver": driver, "queue": "default", "operation": operation})
		if err != nil {
			t.Fatal(err)
		}
		_, err = i.run(lighthouse.Command{Params: raw})
		return err
	}
	for _, name := range []string{"", "missing", "default"} {
		if err := run(name, second.Driver(), "queue:pause"); err == nil {
			t.Fatal("wrong connection accepted", name)
		}
	}
	if err := run("mail", second.Driver(), "queue:unknown"); err == nil {
		t.Fatal("unknown command")
	}
	if _, err := i.run(lighthouse.Command{}); err == nil {
		t.Fatal("malformed command")
	}
	for _, op := range []string{"queue:queues", "queue:pause", "queue:metrics:all", "queue:resume"} {
		if err := run("mail", second.Driver(), op); err != nil {
			t.Fatal(op, err)
		}
		a, err := first.Stats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		b, err := second.Stats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if a.Paused("default") != 0 || (b.Paused("default") > 0) != (op == "queue:pause" || op == "queue:metrics:all") {
			t.Fatal(op, a, b)
		}
	}
}
