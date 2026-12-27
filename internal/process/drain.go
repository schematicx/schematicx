package process

import "time"

// DrainDelay is how long a command's output is still read after it exits, for a child of it that inherited the pipes.
const DrainDelay = time.Second
