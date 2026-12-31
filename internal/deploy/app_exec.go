package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"goforj.dev/internal/compose"
)

// appExecution binds completion to one invocation on the selected replica.
type appExecution struct {
	client    *exec.Cmd
	container string
	token     string
}

// appReceiptScript handles hosts that disable shared memory for containers.
const appReceiptScript = `receipt=$1
if [ ! -w "${receipt%/*}" ]; then receipt=/tmp/${receipt##*/}; fi
`

// saveReceiptScript publishes a complete marker or leaves the last one intact.
const saveReceiptScript = `umask 077
(set -C; printf '%s:%s' "$0" "$status" > "$receipt.$0") && /bin/mv -fT "$receipt.$0" "$receipt"
`

// appWriteScript runs under the Project lock.
// Docker can lose an exec session while the process keeps running. Record its
// exit independently, keeping every user argument out of the shell program.
// A terminal interrupt reaches both processes. The shell must stay alive
// until the App has finished handling the signal and actually exited.
const appWriteScript = appReceiptScript + `shift
trap ':' INT QUIT HUP TERM
"$@"
status=$?
` + saveReceiptScript + `exit "$status"`

// appReadScript bounds the data returned by the replica and ignores symlinks.
const appReadScript = appReceiptScript + `if [ -f "$receipt" ] && [ ! -L "$receipt" ]; then /usr/bin/head -c 64 "$receipt"; fi`

// appProbeScript exercises the actual receipt contract before a custom image
// can run a writer. A probe token can never confirm the App's exit.
const appProbeScript = appReceiptScript + "status=ready\n" + saveReceiptScript + appReadScript

// checkReceipt tests the same replica and filesystem the write will use.
// Once the real command starts, even exit 127 cannot prove it never ran.
func (run appExecution) checkReceipt(ctx context.Context, d composeDeployment) error {
	check, cancel := context.WithTimeout(ctx, appExitTimeout)
	defer cancel()
	token := "probe-" + run.token
	output, err := d.docker(check, "exec", run.container, "/bin/sh", "-c", appProbeScript, token, run.receiptPath()).Output()
	if err == nil && string(output) != token+":ready" {
		err = errors.New("could not read the test receipt")
	}
	if err != nil {
		return fmt.Errorf("App command did not start in %.12s. Check the custom image for /bin/sh, /bin/mv -fT, /usr/bin/head -c and writable /dev/shm or /tmp: %w", run.container, errors.Join(err, check.Err()))
	}
	return nil
}

// receiptPath keeps only the latest token and exit status for each replica.
func (run appExecution) receiptPath() string {
	return "/dev/shm/.forj-exit-" + run.container
}

var errAppExitUnconfirmed = errors.New("an App command may still be running")

const appExitTimeout = 30 * time.Second

// write confirms every started command because even a successful Docker exit
// can mean the terminal detached. Keep the original failure visible to CI.
func (run appExecution) write(ctx context.Context, args []string, out io.Writer) error {
	err := runDeploymentCommand(run.client, out)
	if run.client.Process == nil {
		return err
	}
	check, cancel := context.WithTimeout(context.WithoutCancel(ctx), appExitTimeout)
	defer cancel()
	status, waitErr := run.waitForExit(check, args)
	if waitErr != nil {
		return errors.Join(err, fmt.Errorf("%w in container %.12s: %w", errAppExitUnconfirmed, run.container, waitErr))
	}
	if err == nil && status != 0 {
		return fmt.Errorf("App command exited with status %d after Docker detached", status)
	}
	return err
}

// waitForExit accepts only this invocation's token. An empty exec list, a
// previous command's token or a successful connection cannot establish exit.
func (run appExecution) waitForExit(ctx context.Context, args []string) (int, error) {
	for waiting := false; ; waiting = true {
		raw, err := compose.Docker(ctx, args, "exec", run.container, "/bin/sh", "-c", appReadScript, "check", run.receiptPath()).Output()
		if err != nil {
			return 0, fmt.Errorf("check App command completion: %w", errors.Join(err, ctx.Err()))
		}
		if result, ok := strings.CutPrefix(string(raw), run.token+":"); ok {
			status, err := strconv.ParseUint(result, 10, 8)
			if err != nil {
				return 0, errors.New("invalid App command exit status")
			}
			if waiting {
				deploymentProgress.Infof("The App command finished with status %d. Check its result before retrying.", status)
			}
			return int(status), nil
		}
		if !waiting {
			deploymentProgress.Infof("Waiting up to %s for the App command in %.12s to finish before releasing the deployment lock", appExitTimeout, run.container)
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
