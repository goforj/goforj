// Package deploy plans, publishes and operates GoForj Projects on Docker Compose hosts.
//
// [UseCmd] saves a verified destination for one checkout. [Dispatch] resolves
// runtime commands before the CLI loads local settings. Keep command ownership
// in scope.go so help, completion and execution follow the same rules.
//
// [Cmd.Run] and signed deliveries from [ListenCmd] share deployTo. It can answer
// a preview offline. For a live change, openForDeploy collects consent and
// verifies the daemon, then reconcilePending can finish a prior activation
// before the new checkout builds. Compilation runs outside the Project lock.
// apply rechecks host state under the lock, stages the release and starts it.
// Only finish makes the staged release current.
//
// The hoststate package stores private files on the Docker host. state.go
// validates those files and release.go binds them to a temporary workspace.
// [StatusCmd] compares this history with live containers. When changing how
// writes fail, check recoveryFor in outcome.go and the regression cases in
// docs/designs/compose-deployment-transitions.md.
package deploy
