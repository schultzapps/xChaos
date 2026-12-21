//go:build darwin && cgo

package realtime

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation
#import <Foundation/Foundation.h>

// A menu-bar app with no window is a prime App Nap target: macOS coalesces
// its timers and lowers its priority. A latency-critical activity, held for
// the life of the process, opts out. The Mac can still sleep when idle.
static int xchaosBeginActivity(void) {
	static id activity;
	if (activity != nil) return 1;
	NSActivityOptions o = NSActivityUserInitiatedAllowingIdleSystemSleep | NSActivityLatencyCritical;
	activity = [[NSProcessInfo processInfo] beginActivityWithOptions:o
		reason:@"Forwarding System Link game traffic"];
	return activity != nil;
}
*/
import "C"

import "errors"

func keep() error {
	if C.xchaosBeginActivity() == 0 {
		return errors.New("macOS did not grant the activity")
	}
	return nil
}
