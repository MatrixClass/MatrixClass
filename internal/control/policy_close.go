package control

import "time"

// closeGracePeriod is how long the programs get to close themselves after
// requestClose before the rest is terminated. 极域 waits a second per window;
// one wait for the whole batch is enough and keeps a class-wide cleanup quick.
var closeGracePeriod = 800 * time.Millisecond

// visibleProgramPIDs reports which processes own a visible window. A var so
// tests can say which pids have one.
var visibleProgramPIDs = platformVisibleProgramPIDs
