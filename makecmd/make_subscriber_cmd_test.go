package makecmd

import (
	"path/filepath"
	"testing"

	"goforj.dev/makecmd/internal/makertest"
)

func TestSubscriberCmdRemoveDeletesFileAndWiring(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	makertest.WriteFile(t, "go.mod", "module example.com/testapp\n\ngo 1.24\n")
	makertest.WriteFile(t, filepath.Join("wire", "inject_subscribers_app.go"), `package wire

import (
	"example.com/testapp/internal/resources/eventbus"
	"github.com/goforj/wire"
)

var appSubscriberSet = wire.NewSet(
	ProvideEventSubscribers,
)

type EventSubscribersReady struct{}

func ProvideEventSubscribers(
	eventManager *eventbus.Manager,
) (*EventSubscribersReady, error) {
	return &EventSubscribersReady{}, nil
}
`)

	create := &SubscriberCmd{Name: "Billing:InvoicePaid", OutputDir: defaultSubscriberOutputDir}
	checkPreview(t, create, &create.DryRun, &create.Diff)
	if err := create.Run(); err != nil {
		t.Fatalf("create subscriber: %v", err)
	}

	outputPath := filepath.Join("internal", "billing", "invoice_paid_subscriber.go")
	makertest.AssertContains(t, outputPath, []string{
		"package billing",
		"type InvoicePaidSubscriber struct",
	})
	makertest.AssertContains(t, filepath.Join("wire", "inject_subscribers_app.go"), []string{
		`"example.com/testapp/internal/billing"`,
		"billing.NewInvoicePaidSubscriber",
		"billingInvoicePaidSubscriber *billing.InvoicePaidSubscriber",
		`billingInvoicePaidSubscriberBus := eventManager.Named("default")`,
		"billingInvoicePaidSubscriber.Handle",
	})

	remove := &SubscriberCmd{Name: "Billing:InvoicePaid", OutputDir: defaultSubscriberOutputDir, Remove: true}
	if err := remove.Run(); err != nil {
		t.Fatalf("remove subscriber: %v", err)
	}

	makertest.AssertMissing(t, outputPath)
	makertest.AssertNotContains(t, filepath.Join("wire", "inject_subscribers_app.go"), []string{
		`"example.com/testapp/internal/billing"`,
		"billing.NewInvoicePaidSubscriber",
		"billingInvoicePaidSubscriber *billing.InvoicePaidSubscriber",
		`billingInvoicePaidSubscriberBus := eventManager.Named("default")`,
		"billingInvoicePaidSubscriber.Handle",
	})
}

func TestSubscriberCmdUsesActiveApp(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("FORJ_APP", "reporting")

	makertest.WriteFile(t, "go.mod", "module example.com/testapp\n\ngo 1.24\n")
	makertest.WriteFile(t, filepath.Join("app", "wire", "inject_subscribers_app.go"), `package wire

import (
	"example.com/testapp/internal/resources/eventbus"
	"github.com/goforj/wire"
)

var appSubscriberSet = wire.NewSet(
	ProvideEventSubscribers,
)

type EventSubscribersReady struct{}

func ProvideEventSubscribers(
	eventManager *eventbus.Manager,
) (*EventSubscribersReady, error) {
	return &EventSubscribersReady{}, nil
}
`)
	makertest.WriteFile(t, filepath.Join("app", "reporting", "wire", "inject_subscribers_app.go"), `package wire

import (
	"example.com/testapp/internal/resources/eventbus"
	"github.com/goforj/wire"
)

var appSubscriberSet = wire.NewSet(
	ProvideEventSubscribers,
)

type EventSubscribersReady struct{}

func ProvideEventSubscribers(
	eventManager *eventbus.Manager,
) (*EventSubscribersReady, error) {
	return &EventSubscribersReady{}, nil
}
`)

	cmd := &SubscriberCmd{Name: "Billing:InvoicePaid", OutputDir: defaultSubscriberOutputDir}
	if err := cmd.Run(); err != nil {
		t.Fatalf("create targeted subscriber: %v", err)
	}

	makertest.AssertContains(t, filepath.Join("app", "reporting", "wire", "inject_subscribers_app.go"), []string{
		`"example.com/testapp/internal/billing"`,
		"billing.NewInvoicePaidSubscriber",
		"billingInvoicePaidSubscriber *billing.InvoicePaidSubscriber",
		`billingInvoicePaidSubscriberBus := eventManager.Named("default")`,
		"billingInvoicePaidSubscriber.Handle",
	})
	makertest.AssertNotContains(t, filepath.Join("app", "wire", "inject_subscribers_app.go"), []string{
		`"example.com/testapp/internal/billing"`,
		"billing.NewInvoicePaidSubscriber",
		"billingInvoicePaidSubscriber *billing.InvoicePaidSubscriber",
	})
}
