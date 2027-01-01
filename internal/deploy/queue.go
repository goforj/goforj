package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/rogpeppe/go-internal/lockedfile"
)

// deploymentQueue uses the durable markers as its fallback when bursts outpace the worker.
type deploymentQueue struct {
	pending chan string
	rescan  chan struct{}
}

// newDeploymentQueue bounds memory independently of the number of deliveries.
func newDeploymentQueue() deploymentQueue {
	return deploymentQueue{pending: make(chan string, 64), rescan: make(chan struct{}, 1)}
}

// notify never blocks GitHub on a running build. One scan covers all overflow markers.
func (q deploymentQueue) notify(revision string) {
	select {
	case q.pending <- revision:
	default:
		select {
		case q.rescan <- struct{}{}:
		default:
		}
	}
}

// retryDeploymentQueue gives transient queue I/O errors three delayed retries,
// then leaves durable markers for redelivery or restart without polling history.
func retryDeploymentQueue(ctx context.Context, drain func() error) error {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := drain()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil || attempt == 3 {
			return err
		}
		delay := time.Second << attempt
		deploymentProgress.Warnf("Deployment queue: %v. Retrying queue processing in %s (%d/3)", err, delay, attempt+1)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// queueDirectory keeps pending deliveries bound to the gate that accepted them across restarts.
func (c ListenCmd) queueDirectory() string {
	workflow := ""
	if c.On == "success" {
		workflow = c.Workflow
	}
	gate, _ := json.Marshal([]string{c.Repository, c.Branch, c.On, workflow, c.Target, c.host, c.dockerContext, c.project, c.module, c.daemon})
	return filepath.Join("_data", "forj", "hooks", fmt.Sprintf("%x", sha256.Sum256(gate)))
}

// drain serializes accepted deliveries and keeps successful markers across receiver restarts.
func (c *ListenCmd) drain(ctx context.Context, dir, revision string) error {
	// Gates share a checkout and FETCH_HEAD, so their workers must stay serialized.
	unlock, err := lockDeploymentQueue(ctx, lockedfile.MutexAt(filepath.Join(filepath.Dir(dir), "queue.lock")).Lock)
	if err != nil {
		return err
	}
	defer unlock()
	revisions := []string{revision}
	if revision == "" {
		var err error
		revisions, err = c.pendingDeliveries(dir)
		if err != nil {
			return err
		}
	}
	for _, rev := range revisions {
		if !deploymentCommit.MatchString(rev) {
			continue
		}
		if err := c.processDelivery(ctx, filepath.Join(dir, rev), rev); err != nil {
			return err
		}
	}
	return nil
}

// processDelivery claims a pending marker before invoking the deploy. A
// queue retry after the host changed must never automatically rerun a
// migration merely because recording the result failed.
func (c *ListenCmd) processDelivery(ctx context.Context, path, rev string) error {
	return c.processDeliveryWith(ctx, path, rev, c.deliver)
}

// processDeliveryWith keeps claim persistence and completion policy together for every delivery result.
func (c *ListenCmd) processDeliveryWith(ctx context.Context, path, rev string, deliver func(context.Context, string) error) error {
	state, err := readDeliveryMarker(path)
	if os.IsNotExist(err) {
		// Another drain may have removed a failed delivery.
		return nil
	}
	if err != nil {
		return fmt.Errorf("read delivery %s: %w", rev, err)
	}
	if state != "" {
		if state != deliveryHandled {
			deploymentProgress.Warnf("Deployment %s has no confirmed result. Check %s before retrying manually", rev, deploymentCommand(c.Target, "deploy:status"))
		}
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := writeDeliveryMarker(path, deliveryInProgress); err != nil {
		return fmt.Errorf("claim delivery %s: %w", rev, err)
	}
	if err := deliver(ctx, rev); err != nil {
		if ctx.Err() != nil || recoveryFor(err).keepDelivery {
			// The claim is already durable. Only a queue I/O error warrants
			// another drain attempt. An operator must reconcile this result.
			deploymentProgress.Errorf("Deployment %s has no confirmed result: %v. Check %s before retrying manually. Automatic retries and redelivery will skip this revision.", rev, err, deploymentCommand(c.Target, "deploy:status"))
			return ctx.Err()
		}
		if removeErr := os.Remove(path); removeErr != nil {
			return fmt.Errorf("deployment %s failed (%v), could not clear its marker: %w", rev, err, removeErr)
		}
		if err := syncDeliveryDirectory(filepath.Dir(path)); err != nil {
			return fmt.Errorf("sync removed delivery %s: %w", rev, err)
		}
		deploymentProgress.Errorf("Deployment %s failed, redeliver the event to retry: %v", rev, err)
		return nil
	}
	if err := writeDeliveryMarker(path, deliveryHandled); err != nil {
		return fmt.Errorf("record result for delivery %s: %w", rev, err)
	}
	return nil
}

// lockDeploymentQueue lets an idle listener stop while preserving ownership until a late lock is released.
func lockDeploymentQueue(ctx context.Context, lock func() (func(), error)) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	type result struct {
		unlock func()
		err    error
	}
	acquired := make(chan result)
	go func() {
		unlock, err := lock()
		// An unbuffered handoff leaves cleanup with this goroutine if the caller stops waiting.
		select {
		case acquired <- result{unlock, err}:
		case <-ctx.Done():
			if err == nil {
				unlock()
			}
		}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-acquired:
		if err := ctx.Err(); err != nil {
			if result.err == nil {
				result.unlock()
			}
			return nil, err
		}
		return result.unlock, result.err
	}
}

// pendingDeliveries reports recovery state only during startup or overflow scans.
func (c *ListenCmd) pendingDeliveries(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var pending []string
	var handled, unconfirmed int
	for _, entry := range entries {
		if !deploymentCommit.MatchString(entry.Name()) {
			continue
		}
		state, err := readDeliveryMarker(filepath.Join(dir, entry.Name()))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		switch state {
		case "":
			pending = append(pending, entry.Name())
		case deliveryHandled:
			handled++
		default:
			unconfirmed++
		}
	}
	deploymentProgress.Infof("Deployment queue: %d pending, %d handled, %d unconfirmed (%s)", len(pending), handled, unconfirmed, dir)
	if unconfirmed > 0 {
		deploymentProgress.Warnf("Unconfirmed deliveries require review. Check %s and the queue markers before retrying manually", deploymentCommand(c.Target, "deploy:status"))
	}
	return pending, nil
}
