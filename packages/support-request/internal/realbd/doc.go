// Package realbd holds the helper's integration tests against the real bd.
// Every test file is behind the integration build tag and runs the built
// support-request binary against a throwaway embedded tracker; none of it runs
// in the unit gate. Build it with the integration-checks attribute named in the
// repository's flake.
package realbd
