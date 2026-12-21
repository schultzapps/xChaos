// Package realtime keeps the OS from throttling xChaos while it runs in the
// background. Game traffic is forwarded packet by packet; a process the OS
// puts to sleep for even a few milliseconds delivers packets in clumps,
// which the consoles show as other players stuttering.
package realtime

// Keep asks the OS to treat xChaos as latency-critical for the life of the
// process. It is best effort: on failure it returns an error to log and
// xChaos runs as before.
func Keep() error { return keep() }
