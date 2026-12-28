// Package runner keeps the working folders of agent runs on one machine and starts the agents' programs in them: each
// run's temporary folder, the work item's git worktree, ending the processes left working in them, claude's and
// codex's turns, and claude's PR summaries. It knows nothing about stations, factories, outcomes, the database or
// GitHub; a run is only its number, and a worktree is named by its work item's ref.
package runner
