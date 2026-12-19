// Package billing exercises the boundary between a local transaction and external delivery.
package billing

import (
	"context"
	"errors"

	"example.com/catalog/internal/jobs"
	"example.com/catalog/internal/resources/eventbus"
	"goforj.dev/orm"
	"goforj.dev/queue"
)

// ErrDispatch distinguishes a rejected job from failures after commit.
var ErrDispatch = errors.New("invoice dispatch rejected")

// InvoiceQueued reports a committed request to the notification subscriber.
type InvoiceQueued struct{ OwnerID int64 }

// ResendRequested asks the subscriber to enqueue another copy of an existing invoice.
type ResendRequested struct{ OwnerID int64 }

// Request rolls back the local row on a rejected enqueue. An accepted job
// cannot be recalled if the database subsequently fails to commit.
func Request(
	ctx context.Context,
	db orm.DB,
	dispatcher queue.Dispatcher,
	bus eventbus.Bus,
	ownerID int64,
) error {
	requests := orm.Model[int64]{
		Name:          "invoice_requests",
		Columns:       []string{"owner_id"},
		Keys:          []string{"owner_id"},
		InsertColumns: []string{"owner_id"},
		Bind:          func(v *int64, out []any) { out[0] = v },
		Values:        func(v *int64, out []any) { out[0] = *v },
	}
	err := db.Transaction(ctx, func(tx orm.DB) error {
		if err := requests.Query(tx).Insert(ctx, &ownerID); err != nil {
			return err
		}
		if err := jobs.InvoiceJob.Enqueue(ctx, dispatcher, ownerID); err != nil {
			return errors.Join(ErrDispatch, err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return bus.Publish(ctx, InvoiceQueued{OwnerID: ownerID})
}
