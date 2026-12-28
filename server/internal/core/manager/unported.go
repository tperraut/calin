package manager

// unported are the Rust server's features this package does not have yet. Start names them in the
// log; each one's place is the file of its name, or a method that returns notPorted.
var unported = []string{
	"workflow runs",
	"automations",
	"shipping and pull requests",
	"issues",
	"links to GitHub work",
	"the work watcher",
	"clean-up of merged work",
	"freeing build folders",
	"pulling the home repo",
}
