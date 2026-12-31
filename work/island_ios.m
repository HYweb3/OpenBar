#import <UIKit/UIKit.h>
#include "_cgo_export.h"

// OpenBarIsland tells which side the island is on as the screen turns. Turned
// from one side to the other neither the size nor the safe area changes, so
// UIKit lays nothing out again: the scene's geometry is watched instead.
@interface OpenBarIsland : NSObject
@property(nonatomic, weak) UIWindowScene *scene;
@end

@implementation OpenBarIsland

- (void)watch:(UIScene *)scene {
	if (scene == self.scene || ![scene isKindOfClass:UIWindowScene.class]) return;
	[self.scene removeObserver:self forKeyPath:@"effectiveGeometry"];
	self.scene = (UIWindowScene *)scene;
	[scene addObserver:self forKeyPath:@"effectiveGeometry" options:NSKeyValueObservingOptionInitial context:nil];
}

- (void)observeValueForKeyPath:(NSString *)path ofObject:(id)scene change:(NSDictionary *)change context:(void *)context {
	int side = 0; // islandLeft is 1, islandRight 2
	switch (((UIWindowScene *)scene).effectiveGeometry.interfaceOrientation) {
	case UIInterfaceOrientationLandscapeRight: side = 1; break; // named by the home button's side
	case UIInterfaceOrientationLandscapeLeft: side = 2; break;
	default: break;
	}
	openbarIslandMoved(side);
}

@end

void openbarWatchIsland(void) {
	static OpenBarIsland *island;
	dispatch_async(dispatch_get_main_queue(), ^{
		if (UIDevice.currentDevice.userInterfaceIdiom != UIUserInterfaceIdiomPhone) return;
		island = [OpenBarIsland new];
		[NSNotificationCenter.defaultCenter addObserverForName:UISceneDidActivateNotification object:nil queue:nil
			usingBlock:^(NSNotification *n) { [island watch:n.object]; }];
		for (UIScene *scene in UIApplication.sharedApplication.connectedScenes) [island watch:scene];
	});
}
