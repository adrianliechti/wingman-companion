package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>

// go-shell builds the application menu before AppKit finishes launching.
// Keep its termination action and keyboard shortcut, matching the tray title.
static void setQuitTitleOnLaunch(void) {
	@autoreleasepool {
		[NSNotificationCenter.defaultCenter addObserverForName:NSApplicationDidFinishLaunchingNotification
			object:nil queue:nil usingBlock:^(NSNotification *note) {
				NSMenu *appMenu = NSApp.mainMenu.itemArray.firstObject.submenu;
				for (NSMenuItem *item in appMenu.itemArray) {
					if (item.action == @selector(terminate:)) {
						item.title = @"Quit";
						break;
					}
				}
			}];
	}
}
*/
import "C"

func init() {
	C.setQuitTitleOnLaunch()
}
