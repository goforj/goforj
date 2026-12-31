package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/hoststate"
)

// interruptedWriteContext cancels only after Docker has accepted the fixture's write.
func interruptedWriteContext(t *testing.T, mode string) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	if mode != "cancel" {
		return ctx
	}
	path, err := filepath.Abs("changing")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := os.Stat(path); err == nil {
					cancel()
					return
				}
			}
		}
	}()
	return ctx
}

// TestInterruptedProxyWrites keeps an independent writer out until every interrupted ingress mutation is reconciled.
func TestInterruptedProxyWrites(t *testing.T) {
	const script = `"volume create") if test ! -e owner; then echo "${4#*=}" >owner; fi;;
"ps -a")
 case "$OPERATION" in
 launch) ;;
 start) echo 'forj-ingress go-v1';;
 *) echo 'running forj-ingress go-v1';;
 esac;;
"ps --no-trunc") ;;
"image inspect") echo 'go-v1 sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa';;
"network inspect") if test "$OPERATION" = create; then exit 1; fi; echo '|shop-production';;
"exec forj-ingress"|"exec forj-proxy")
 case "$3 $4" in
 'ingress health'|'ingress check') exit 0;;
 'ingress list') echo '[]'; exit 0;;
 esac
 : > changing
 if test "$INTERRUPT" = cancel; then exec /bin/sleep 10; fi
 exit "$WRITE_EXIT";;
"run -d"|"start forj-ingress"|"network create"|"network connect"|"rm aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"|"image tag")
 : > changing
 if test "$INTERRUPT" = cancel; then exec /bin/sleep 10; fi
 exit "$WRITE_EXIT";;`
	for _, operation := range []string{"launch", "start", "create", "connect", "publish", "legacy publish", "remove handoff", "promote"} {
		for _, mode := range []string{"disconnect", "cancel", "definitive"} {
			if operation == "remove handoff" && mode == "cancel" {
				continue
			}
			t.Run(operation+"/"+mode, func(t *testing.T) {
				h := fakeHost(t, script)
				t.Setenv("OPERATION", operation)
				t.Setenv("INTERRUPT", mode)
				t.Setenv("WRITE_EXIT", "255")
				if mode == "definitive" {
					t.Setenv("WRITE_EXIT", "1")
				}
				t.Setenv("FORJ_INGRESS_IMAGE", "fixture-image")
				stack := handoffStack()
				stack.Name = h.project
				unlock, err := lockDeploymentHost(t.Context(), nil, h.project, lockDeploy)
				if err != nil {
					t.Fatal(err)
				}
				ctx := interruptedWriteContext(t, mode)
				switch operation {
				case "publish", "legacy publish":
					stack.legacyProxy = operation == "legacy publish"
					err = stack.proxyRoute(ctx, nil, "publish")
				case "remove handoff":
					err = removeStoppedHandoff(ctx, nil, strings.Repeat("a", 64))
				case "promote":
					err = (deploymentRelease{Project: h.project, Manifest: "services: {app: {image: shop-app}}"}).promoteHandoff(ctx, nil, []serviceImage{{"app", "candidate"}})
				default:
					err = stack.prepareProxy(ctx, nil, "amd64", "")
				}
				err = unlockDeployment(h.project, err, unlock)
				if _, statErr := os.Stat("changing"); statErr != nil || err == nil {
					t.Fatalf("write was not exercised: %v, %v", statErr, err)
				}
				unknown := mode != "definitive"
				if errors.Is(err, errDockerExitUnconfirmed) != unknown {
					t.Fatalf("wrong completion classification: %v", err)
				}
				if !unknown {
					if _, err := os.Stat("owner"); !os.IsNotExist(err) {
						t.Fatalf("definitive failure retained ownership: %v", err)
					}
					return
				}
				if _, err := lockDeploymentHost(t.Context(), nil, h.project, lockDeploy); err == nil || !strings.Contains(err.Error(), "deployment lock held") {
					t.Fatalf("competing writer entered an unfinished change: %v", err)
				}
				trace, err := os.ReadFile("docker.log")
				if err != nil || strings.Contains(string(trace), "volume rm") || strings.Contains(string(trace), "image rm") {
					t.Fatalf("compensating removal after result loss: %s, %v", trace, err)
				}
				// Reconciliation is an explicit operator action after checking the daemon.
				if err := os.Remove("owner"); err != nil {
					t.Fatal(err)
				}
				release, err := lockDeploymentHost(t.Context(), nil, h.project, lockDeploy)
				if err != nil {
					t.Fatal(err)
				}
				if err := release(); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// TestDeliveryClaimLostResult exercises a real pending claim before restart and redelivery.
func TestDeliveryClaimLostResult(t *testing.T) {
	for _, outcome := range []struct {
		name     string
		err      error
		retained bool
	}{
		{"success", nil, true},
		{"definitive", errors.New("build rejected"), false},
		{"Docker write", errDockerExitUnconfirmed, true},
		{"App command", errAppExitUnconfirmed, true},
		{"helper cleanup", hoststate.ErrCleanupUnconfirmed, true},
		{"committed result", errDeploymentResultUnconfirmed, true},
		{"detached migration", compose.ErrMigrationUnconfirmed, true},
		{"child deadline", context.DeadlineExceeded, true},
		{"child cancellation", context.Canceled, true},
	} {
		t.Run(outcome.name, func(t *testing.T) {
			dir := t.TempDir()
			rev := strings.Repeat("1", 40)
			path := filepath.Join(dir, rev)
			if _, _, err := acceptDeliveryMarker(path); err != nil {
				t.Fatal(err)
			}
			cmd := ListenCmd{Target: "production"}
			calls := 0
			err := cmd.processDeliveryWith(t.Context(), path, rev, func(context.Context, string) error {
				calls++
				if state, err := readDeliveryMarker(path); err != nil || state != deliveryInProgress {
					t.Fatalf("delivery ran without durable claim: %q, %v", state, err)
				}
				return outcome.err
			})
			if (err != nil) != (outcome.err != nil && outcome.retained) {
				t.Fatalf("wrong result: %v", err)
			}
			created, pending, err := acceptDeliveryMarker(path)
			if err != nil || created == outcome.retained || pending == outcome.retained {
				t.Fatalf("wrong redelivery result: created=%t pending=%t error=%v", created, pending, err)
			}
			if !outcome.retained {
				if err := cmd.processDeliveryWith(t.Context(), path, rev, func(context.Context, string) error { calls++; return nil }); err != nil || calls != 2 {
					t.Fatalf("definitive failure could not be redelivered: calls=%d, %v", calls, err)
				}
				return
			}
			restarted := ListenCmd{Target: "production"}
			if pending, err := restarted.pendingDeliveries(dir); err != nil || len(pending) != 0 {
				t.Fatalf("restart requeued an unconfirmed result: %v, %v", pending, err)
			}
			if err := restarted.processDeliveryWith(t.Context(), path, rev, func(context.Context, string) error { calls++; return nil }); err != nil || calls != 1 {
				t.Fatalf("redelivery replayed the deployment: calls=%d, %v", calls, err)
			}
		})
	}
}

// TestInterruptedUnroute keeps withdrawal and disconnect exclusive until Docker confirms each result.
func TestInterruptedUnroute(t *testing.T) {
	const script = `"volume create") if test ! -e owner; then echo "${4#*=}" >owner; fi;;
"container inspect") echo go-v1;;
"exec forj-ingress")
 case "$3 $4" in
 'ingress list') echo '[{"project":"shop-production","domain":"shop.example.com","upstream":"shop-production-web:3000"}]'; exit 0;;
 'ingress drain') exit 0;;
 'ingress remove') if test "$OPERATION" != remove; then exit 0; fi;;
 *) exit 72;;
 esac
 : > changing
 if test "$INTERRUPT" = cancel; then exec /bin/sleep 10; fi
 exit 255;;
"inspect -f") echo shop-production-ingress;;
"network disconnect")
 : > changing
 if test "$INTERRUPT" = cancel; then exec /bin/sleep 10; fi
 exit 255;;`
	for _, operation := range []string{"remove", "disconnect"} {
		for _, mode := range []string{"disconnect", "cancel"} {
			t.Run(operation+"/"+mode, func(t *testing.T) {
				h := fakeHost(t, script)
				h.record.History.Active.Domain = "shop.example.com"
				writeFakeHost(t, h)
				t.Setenv("OPERATION", operation)
				t.Setenv("INTERRUPT", mode)
				cmd := UnrouteCmd{Target: "production", NoInteraction: true}
				err := cmd.Run(interruptedWriteContext(t, mode))
				if !errors.Is(err, errDockerExitUnconfirmed) || !strings.Contains(err.Error(), "kept forj-deploy-lock-shop-production") {
					t.Fatalf("lost ingress write released ownership: %v", err)
				}
				if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "deployment lock held") {
					t.Fatalf("competing withdrawal was not blocked: %v", err)
				}
				trace, err := os.ReadFile("docker.log")
				if err != nil || strings.Count(string(trace), "ingress remove") != 1 || strings.Contains(string(trace), "volume rm") {
					t.Fatalf("lost withdrawal triggered another write: %s, %v", trace, err)
				}
			})
		}
	}
}

// TestProxyReadFailure preserves retryable inspection errors and pre-start cancellation.
func TestProxyReadFailure(t *testing.T) {
	fakeHost(t, `"exec forj-ingress") exit 255;;`)
	stack := handoffStack()
	if err := stack.proxyRoute(t.Context(), nil, "check"); err == nil || deploymentOutcomeUnconfirmed(err) {
		t.Fatalf("inspection incorrectly became an unconfirmed write: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := proxyDockerChange(ctx, nil, "exec", proxyContainer, "ingress", "register"); !errors.Is(err, context.Canceled) || deploymentOutcomeUnconfirmed(err) {
		t.Fatalf("unstarted write retained ownership: %v", err)
	}
}

// TestLostLockCreation avoids removing a volume while Docker may still be creating it.
func TestLostLockCreation(t *testing.T) {
	fakeHost(t, `"volume create") echo "${4#*=}" >owner; exit 255;;`)
	if _, err := lockDeploymentHost(t.Context(), nil, "shop-production", lockDeploy); !errors.Is(err, errDockerExitUnconfirmed) {
		t.Fatalf("lock creation loss was treated as definitive: %v", err)
	}
	trace, err := os.ReadFile("docker.log")
	if err != nil || strings.Contains(string(trace), "volume rm") || strings.Contains(string(trace), "volume inspect") {
		t.Fatalf("unconfirmed create triggered compensating operations: %s, %v", trace, err)
	}
}

// TestInterruptedRollbackProbe prevents a lost build result from triggering replacement or tag deletion.
func TestInterruptedRollbackProbe(t *testing.T) {
	for _, mode := range []string{"disconnect", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			fakeHost(t, `"compose -p") : > changing; if test "$INTERRUPT" = cancel; then exec /bin/sleep 10; fi; exit 255;;`)
			t.Setenv("INTERRUPT", mode)
			if err := os.MkdirAll(deploymentDir, 0700); err != nil {
				t.Fatal(err)
			}
			stack := handoffStack()
			stack.Services["app"]["environment"].(map[string]string)["FORJ_APP"] = "app"
			allowed, err := stack.checkRollbackApp(interruptedWriteContext(t, mode), nil, "candidate", nil)
			if allowed || !errors.Is(err, errDockerExitUnconfirmed) || stack.rollbackState != nil {
				t.Fatalf("unknown role probe allowed a rollback: %t, %v", allowed, err)
			}
		})
	}
}

// TestRecoveryPreservesUnconfirmedResult prevents compensating activation for every uncertain write category.
func TestRecoveryPreservesUnconfirmedResult(t *testing.T) {
	r := deploymentRelease{Project: "shop", Daemon: "daemon"}
	h := deploymentHistory{Active: r}
	for _, outcome := range []error{errDockerExitUnconfirmed, errAppExitUnconfirmed, hoststate.ErrCleanupUnconfirmed, errDeploymentResultUnconfirmed} {
		if got := h.recoverActivation(t.Context(), nil, nil, r, func(context.Context, deploymentRelease, string) error {
			t.Fatal("recovery raced an unconfirmed result")
			return nil
		}, outcome); got != outcome || !needsHandoffRecovery(got) {
			t.Fatalf("lost completion state: %v", got)
		}
	}
}

// TestActivatedDeliveryResultLoss retains the revision when ingress fails after the App has started.
func TestActivatedDeliveryResultLoss(t *testing.T) {
	fakeHost(t, `"exec forj-ingress") exit 1;;`)
	stack := handoffStack()
	stack.legacyProxy = true
	if err := os.MkdirAll(deploymentDir, 0700); err != nil {
		t.Fatal(err)
	}
	r := deploymentRelease{Inputs: fixtureReleaseInputs(t)}
	calls := 0
	err := (deploymentHistory{}).deploy(t.Context(), nil, &stack, r, false, func(context.Context, deploymentRelease, string) error {
		calls++
		return nil
	})
	if calls != 1 || !errors.Is(err, errDeploymentResultUnconfirmed) || errors.Is(err, errDockerExitUnconfirmed) {
		t.Fatalf("definitive ingress failure lost successful activation: calls=%d, %v", calls, err)
	}
}

// TestActivatedHistoryResultLoss marks a failed history save after Compose succeeded as unsafe to replay.
func TestActivatedHistoryResultLoss(t *testing.T) {
	h := fakeHost(t, `"compose --project-name") /bin/cat > activated;;`)
	if err := h.workingFiles(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.work.close() })
	r := h.record.History.Active
	r.Manifest = deploymentHeader + "services: {app: {image: fixture-app}}\n"
	h.record.Pending = &pendingRelease{Release: r, Environment: h.record.Environment}
	unlock, err := lockDeploymentHost(t.Context(), nil, h.project, lockDeploy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unlock() })
	t.Setenv("FORJ_FAKE_SAVE_FAIL", "1")
	stack := newDeploymentStack(h.project)
	err = (Cmd{}).activateStaged(t.Context(), &stack, h, h.record.History)
	if _, statErr := os.Stat("activated"); statErr != nil || !errors.Is(err, errDeploymentResultUnconfirmed) {
		t.Fatalf("running deployment became retryable after history failure: %v, %v", statErr, err)
	}
}

// TestDeliveryChildCancellation preserves the delivery deadline even when branch validation masks the subprocess error.
func TestDeliveryChildCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := (&ListenCmd{Branch: "main"}).deliver(ctx, strings.Repeat("1", 40))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("delivery lost child cancellation: %v", err)
	}
}

// TestDeliveryRecordingFailure keeps the original claim when a successful deploy cannot save its result.
func TestDeliveryRecordingFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires enforced POSIX directory permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, strings.Repeat("1", 40))
	if _, _, err := acceptDeliveryMarker(path); err != nil {
		t.Fatal(err)
	}
	cmd := ListenCmd{Target: "production"}
	err := cmd.processDeliveryWith(t.Context(), path, strings.Repeat("1", 40), func(context.Context, string) error {
		return os.Chmod(dir, 0500)
	})
	if chmodErr := os.Chmod(dir, 0700); chmodErr != nil {
		t.Fatal(chmodErr)
	}
	if err == nil || !strings.Contains(err.Error(), "record result") {
		t.Fatalf("recording failure was lost: %v", err)
	}
	if state, err := readDeliveryMarker(path); err != nil || state != deliveryInProgress {
		t.Fatalf("recording failure discarded its claim: %q, %v", state, err)
	}
	if created, pending, err := acceptDeliveryMarker(path); err != nil || created || pending {
		t.Fatalf("recording failure accepted redelivery: %t, %t, %v", created, pending, err)
	}
}

// TestHandoffCleanupResult preserves unknown deletion results while keeping definite cleanup failures best effort.
func TestHandoffCleanupResult(t *testing.T) {
	for _, code := range []string{"1", "255"} {
		t.Run(code, func(t *testing.T) {
			fakeHost(t, `"image rm") exit "$WRITE_EXIT";;`)
			t.Setenv("WRITE_EXIT", code)
			err := finishHandoffRecovery(t.Context(), nil, []serviceImage{{"app", "private-tag"}}, nil)
			if errors.Is(err, errDockerExitUnconfirmed) != (code == "255") || (err == nil) != (code == "1") {
				t.Fatalf("cleanup lost its completion policy: %v", err)
			}
		})
	}
}
