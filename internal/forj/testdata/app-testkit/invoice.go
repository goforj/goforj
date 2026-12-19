// Package jobs delivers receipts through the App's configured mailer.
package jobs

import (
	"context"
	"fmt"

	"goforj.dev/mail"
	"goforj.dev/queue"
)

// InvoiceJob carries the persisted account ID across the dispatch boundary.
var InvoiceJob = queue.Define[int64]("invoice")

// SendInvoice uses the App's mailer so a failed delivery reaches the worker.
func SendInvoice(sender *mail.Mailer) func(context.Context, int64) error {
	return func(ctx context.Context, ownerID int64) error {
		return sender.Send(ctx, mail.Message{
			From:    &mail.Recipient{Email: "billing@example.com"},
			To:      []mail.Recipient{{Email: "owner@example.com"}},
			Subject: fmt.Sprintf("Invoice for account %d", ownerID),
			Text:    "Created",
		})
	}
}
