// Package runner keeps the working folders of agent runs on one machine and starts the agents' programs in them: each
// run's temporary folder, the work item's git worktree, ending the processes left working in them, claude's and
// codex's turns, and claude's PR summaries. It knows nothing about stations, factories, outcomes, the database or
// GitHub; a run is only its number, and a worktree is named by its work item's ref.
//
// Work does all of it; it composes Folders and Agents. The engine never calls it: it hands each turn out as a job of
// Jobs and each piece of work in the folders as an action, an ActionRequest naming a Work method, which Work.Do carries
// out. Requests and answers are plain data, naming a repo by owner/repo and a folder by ref and run, so no path, func or
// error type crosses to the engine. An error's text may still name a path from git's or the OS's message: it is read by
// people, never parsed.
//
// Local is the program's own runner. It announces its places and the providers whose programs it cannot start, then
// takes the jobs, starts each turn with Work.Start and sends its output back as reports numbered from 1, the last
// carrying the turn's end, sending again from the number Jobs expects when it refuses one; beside them it takes and
// answers the actions.
package runner
