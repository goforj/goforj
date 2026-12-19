// Package wire binds subscribers once for both production and isolated Apps.
package wire

import (
	"context"

	"example.com/catalog/internal/billing"
	"example.com/catalog/internal/jobs"
	"example.com/catalog/internal/resources/eventbus"
	"example.com/catalog/internal/resources/notifications"
	"github.com/goforj/wire"
	"goforj.dev/notification"
	"goforj.dev/queue"
)

// appSubscriberSet keeps subscriptions in the App's provider graph.
var appSubscriberSet = wire.NewSet(ProvideEventSubscribers)

// EventSubscribersReady requires both registrations before requests can run.
type EventSubscribersReady struct{}

// ProvideEventSubscribers binds the App's actual senders and dispatcher.
func ProvideEventSubscribers(
	manager *eventbus.Manager,
	senders *notifications.Manager,
	dispatcher queue.Dispatcher,
) (*EventSubscribersReady, error) {
	bus := manager.Default()
	_, err := bus.Subscribe(context.Background(), func(ctx context.Context, event billing.InvoiceQueued) error {
		return senders.Default().Send(ctx, notification.Message{Body: "Created"})
	})
	if err != nil {
		return nil, err
	}
	_, err = bus.Subscribe(context.Background(), func(ctx context.Context, event billing.ResendRequested) error {
		return jobs.InvoiceJob.Enqueue(ctx, dispatcher, event.OwnerID)
	})
	if err != nil {
		return nil, err
	}
	return &EventSubscribersReady{}, nil
}
