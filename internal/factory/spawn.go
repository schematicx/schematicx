package factory

// MaxSpawnDepth is how many levels of spawns go below the main line: a run at that depth spawns no further.
const MaxSpawnDepth = 2

// SpawnedBy is the agent that spawned a run: its run, station and number.
type SpawnedBy struct {
	RunID   int64
	Station string
	Number  int
}

// QueuedSpawn is a queued spawned run of agent Number at Station on Item, with the title and message its spawner gave
// it and its depth below the main line.
type QueuedSpawn struct {
	ID        int64
	Item      WorkItem
	Station   string
	Number    int
	SpawnedBy SpawnedBy
	Title     string
	Message   string
	Depth     int
	// Resume is how a spawned run queued again, held for a sign-in, resumes its session; its Prompt is "" for a run
	// that starts afresh.
	Resume QueuedResume
}

// SpawnTally counts the spawns of every run of one agent: those whose results are not collected yet, and all of them
// by station.
type SpawnTally struct {
	Uncollected int
	ByStation   map[string]int
}

// Spawn is a spawned run of an agent: its station and number, the local branch it works on, "" for a read-only spawn
// or one not started yet, whether it has ended, done or failed, and the number of the sub-issue its spawner gave it to
// build, 0 when it gave none.
type Spawn struct {
	RunID    int64
	Station  string
	Number   int
	Branch   string
	Ended    bool
	Subissue int
}

// WaitingSpawner is a run that waits on its spawns, every one of which it has not collected having ended: its work
// item and, when it is a spawned run itself, its own spawn.
type WaitingSpawner struct {
	ID    int64
	Item  WorkItem
	Spawn *QueuedSpawn
}

// Collected is what collecting a spawner's spawns gives: their results, oldest first, the spawner's claude session and
// the tokens its turns so far used, and the work item's seq after the change.
type Collected struct {
	Results []SpawnResult
	Session string
	Usage   Usage
	Seq     int64
}

// SpawnResult is what a spawned run of agent Number at Station, given Title, hands its spawner: a done run's Outcome,
// "" when its station has none, and Summary, or a failed run's Reason, the Branch it worked on, "" for a read-only
// spawn, and the Subissue it was given to build, 0 for none.
type SpawnResult struct {
	Station  string
	Number   int
	Title    string
	Status   Status
	Outcome  string
	Summary  string
	Reason   string
	Branch   string
	Subissue int
}
