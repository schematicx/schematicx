// Package runner keeps the working folders of agent runs on one machine and starts the agents' programs in them: each
// run's temporary folder, the work item's git worktree, ending the processes left working in them, claude's and
// codex's turns, and claude's PR summaries. It knows nothing about stations, factories, outcomes, the database or
// GitHub; a run is only its number, and a worktree is named by its work item's ref.
//
// Work is what the engine asks for all of it, as engine.Work: its requests and answers are plain data, naming a repo by
// owner/repo and a folder by ref and run, so no path, func or error type crosses to the engine. An error's text may
// still name a path from git's or the OS's message: it is read by people, never parsed. It composes Folders and
// Agents. RepoRemote lets a remote that takes folders be asked by repo name.
//
// The engine does not start turns through Work: it hands each out as a job of Jobs. Local is the program's own runner,
// which takes the jobs, starts each turn with Work.Start and sends its output back as reports numbered from 1, the last
// carrying the turn's end, sending again from the number Jobs expects when it refuses one.
package runner
