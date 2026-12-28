// Package runner keeps the working folders of agent runs on one machine: each run's temporary folder, the work item's
// git worktree, and ending the processes left working in them. It knows nothing about stations, factories, outcomes,
// the database or GitHub; a run is only its number, and a worktree is named by its work item's ref.
package runner
