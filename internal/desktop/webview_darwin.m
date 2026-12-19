//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#include <stdlib.h>

extern char* goOpenFile(const char* path);
extern char* goOpenLinkedTab(const char* tabID, const char* docID);
extern int goCountLinkedDocs(const char* tabID, const char* docID);
extern char* goSaveTabHTML(const char* tabID, const char* docID, const char* destPath, int includeLinked);
extern int goPrepareRestart(void);

static NSString* jsEscapeString(NSString* str) {
    if (!str) return @"\"\"";
    NSData* data = [NSJSONSerialization dataWithJSONObject:@[str] options:0 error:nil];
    if (!data) return @"\"\"";
    NSString* arr = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
    if (arr.length < 2) return @"\"\"";
    return [arr substringWithRange:NSMakeRange(1, arr.length - 2)];
}

static BOOL isMarkdownPath(NSString* path) {
    if (!path) return NO;
    NSString* ext = path.pathExtension.lowercaseString;
    return [ext isEqualToString:@"md"] ||
           [ext isEqualToString:@"markdown"] ||
           [ext isEqualToString:@"mdown"] ||
           [ext isEqualToString:@"mkd"];
}

static NSArray<NSString*>* markdownPathsFromPasteboard(NSPasteboard* pb) {
    NSDictionary* opts = @{NSPasteboardURLReadingFileURLsOnlyKey: @YES};
    NSArray<NSURL*>* urls = [pb readObjectsForClasses:@[[NSURL class]] options:opts];
    NSMutableArray<NSString*>* result = [NSMutableArray array];
    for (NSURL* url in urls) {
        if (url.isFileURL && isMarkdownPath(url.path)) {
            [result addObject:url.path];
        }
    }
    return result;
}

@interface MD2HTMLWebView : WKWebView
@property (nonatomic, copy) void (^onFilesDropped)(NSArray<NSString*>* paths);
@property (nonatomic, copy) void (^onDragActiveChanged)(BOOL active);
@end

@implementation MD2HTMLWebView

- (instancetype)initWithFrame:(NSRect)frame configuration:(WKWebViewConfiguration*)configuration {
    self = [super initWithFrame:frame configuration:configuration];
    if (self) {
        [self unregisterDraggedTypes];
        [self registerForDraggedTypes:@[NSPasteboardTypeFileURL]];
    }
    return self;
}

- (NSDragOperation)draggingEntered:(id<NSDraggingInfo>)sender {
    NSArray<NSString*>* paths = markdownPathsFromPasteboard(sender.draggingPasteboard);
    if (paths.count > 0) {
        if (self.onDragActiveChanged) self.onDragActiveChanged(YES);
        return NSDragOperationCopy;
    }
    return NSDragOperationNone;
}

- (NSDragOperation)draggingUpdated:(id<NSDraggingInfo>)sender {
    NSArray<NSString*>* paths = markdownPathsFromPasteboard(sender.draggingPasteboard);
    if (paths.count > 0) {
        return NSDragOperationCopy;
    }
    return NSDragOperationNone;
}

- (void)draggingExited:(id<NSDraggingInfo>)sender {
    (void)sender;
    if (self.onDragActiveChanged) self.onDragActiveChanged(NO);
}

- (void)draggingEnded:(id<NSDraggingInfo>)sender {
    (void)sender;
    if (self.onDragActiveChanged) self.onDragActiveChanged(NO);
}

- (BOOL)prepareForDragOperation:(id<NSDraggingInfo>)sender {
    return markdownPathsFromPasteboard(sender.draggingPasteboard).count > 0;
}

- (BOOL)performDragOperation:(id<NSDraggingInfo>)sender {
    if (self.onDragActiveChanged) self.onDragActiveChanged(NO);
    NSArray<NSString*>* paths = markdownPathsFromPasteboard(sender.draggingPasteboard);
    if (paths.count == 0) {
        return NO;
    }
    if (self.onFilesDropped) {
        self.onFilesDropped(paths);
    }
    return YES;
}

- (void)willOpenMenu:(NSMenu*)menu withEvent:(NSEvent*)event {
    [super willOpenMenu:menu withEvent:event];
    for (NSMenuItem* item in menu.itemArray) {
        if ([item.identifier isEqualToString:@"WKMenuItemIdentifierOpenLinkInNewWindow"] ||
            [item.title isEqualToString:@"Open Link in New Window"]) {
            item.title = @"Open Link in New Tab";
        }
    }
}

@end

@interface MD2HTMLAppDelegate : NSObject <NSApplicationDelegate, WKScriptMessageHandler, WKNavigationDelegate, WKUIDelegate>
@property (nonatomic, strong) NSWindow* window;
@property (nonatomic, strong) MD2HTMLWebView* webView;
@property (nonatomic, copy) NSString* baseURL;
@property (nonatomic, copy) NSString* pendingActiveID;
@property (nonatomic, copy) NSString* initialTheme;
@property (nonatomic, assign) BOOL pageReady;
@end

@implementation MD2HTMLAppDelegate

- (void)buildMainMenu {
    NSMenu* mainMenu = [[NSMenu alloc] init];

    // App menu
    NSMenuItem* appMenuItem = [[NSMenuItem alloc] init];
    NSMenu* appMenu = [[NSMenu alloc] init];
    [appMenu addItemWithTitle:@"About md2html" action:@selector(orderFrontStandardAboutPanel:) keyEquivalent:@""];
    [appMenu addItem:[NSMenuItem separatorItem]];
    [appMenu addItemWithTitle:@"Settings…" action:@selector(menuOpenSettings:) keyEquivalent:@","];
    [appMenu addItem:[NSMenuItem separatorItem]];
    [appMenu addItemWithTitle:@"Hide md2html" action:@selector(hide:) keyEquivalent:@"h"];
    NSMenuItem* hideOthers = [appMenu addItemWithTitle:@"Hide Others" action:@selector(hideOtherApplications:) keyEquivalent:@"h"];
    hideOthers.keyEquivalentModifierMask = NSEventModifierFlagCommand | NSEventModifierFlagOption;
    [appMenu addItemWithTitle:@"Show All" action:@selector(unhideAllApplications:) keyEquivalent:@""];
    [appMenu addItem:[NSMenuItem separatorItem]];
    [appMenu addItemWithTitle:@"Quit md2html" action:@selector(terminate:) keyEquivalent:@"q"];
    appMenuItem.submenu = appMenu;
    [mainMenu addItem:appMenuItem];

    // File menu
    NSMenuItem* fileMenuItem = [[NSMenuItem alloc] init];
    NSMenu* fileMenu = [[NSMenu alloc] initWithTitle:@"File"];
    [fileMenu addItemWithTitle:@"Open…" action:@selector(menuOpenFiles:) keyEquivalent:@"o"];
    [fileMenu addItemWithTitle:@"Reload" action:@selector(menuReloadTab:) keyEquivalent:@"r"];
    [fileMenu addItemWithTitle:@"Rename Tab…" action:@selector(menuRenameTab:) keyEquivalent:@""];
    [fileMenu addItem:[NSMenuItem separatorItem]];
    [fileMenu addItemWithTitle:@"Download HTML…" action:@selector(menuSaveHTML:) keyEquivalent:@"s"];
    [fileMenu addItem:[NSMenuItem separatorItem]];
    [fileMenu addItemWithTitle:@"Close Tab" action:@selector(menuCloseTab:) keyEquivalent:@"w"];
    fileMenuItem.submenu = fileMenu;
    [mainMenu addItem:fileMenuItem];

    // Edit menu
    NSMenuItem* editMenuItem = [[NSMenuItem alloc] init];
    NSMenu* editMenu = [[NSMenu alloc] initWithTitle:@"Edit"];
    [editMenu addItemWithTitle:@"Undo" action:@selector(undo:) keyEquivalent:@"z"];
    [editMenu addItemWithTitle:@"Redo" action:@selector(redo:) keyEquivalent:@"Z"];
    [editMenu addItem:[NSMenuItem separatorItem]];
    [editMenu addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
    [editMenu addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
    [editMenu addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
    [editMenu addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];
    editMenuItem.submenu = editMenu;
    [mainMenu addItem:editMenuItem];

    // Window menu
    NSMenuItem* winMenuItem = [[NSMenuItem alloc] init];
    NSMenu* winMenu = [[NSMenu alloc] initWithTitle:@"Window"];
    [winMenu addItemWithTitle:@"Minimize" action:@selector(performMiniaturize:) keyEquivalent:@"m"];
    [winMenu addItemWithTitle:@"Zoom" action:@selector(performZoom:) keyEquivalent:@""];
    winMenuItem.submenu = winMenu;
    [mainMenu addItem:winMenuItem];

    NSApp.mainMenu = mainMenu;
    NSApp.windowsMenu = winMenu;
}

- (void)evalJS:(NSString*)script {
    dispatch_async(dispatch_get_main_queue(), ^{
        [self.webView evaluateJavaScript:script completionHandler:nil];
    });
}

- (void)refreshUIWithActiveID:(NSString*)activeID {
    if (!self.pageReady) {
        self.pendingActiveID = activeID;
        return;
    }
    NSString* js;
    if (activeID.length > 0) {
        js = [NSString stringWithFormat:@"window.__md2htmlRefresh && window.__md2htmlRefresh(%@);", jsEscapeString(activeID)];
    } else {
        js = @"window.__md2htmlRefresh && window.__md2htmlRefresh();";
    }
    [self evalJS:js];
}

- (void)openPaths:(NSArray<NSString*>*)paths {
    NSString* lastID = nil;
    for (NSString* path in paths) {
        char* idPtr = goOpenFile(path.UTF8String);
        if (idPtr != NULL) {
            NSString* tabID = [NSString stringWithUTF8String:idPtr];
            free(idPtr);
            if (tabID.length > 0) {
                lastID = tabID;
            }
        }
    }
    if (lastID.length > 0) {
        [self refreshUIWithActiveID:lastID];
        [self.window makeKeyAndOrderFront:nil];
        [NSApp activateIgnoringOtherApps:YES];
    }
}

- (void)showOpenPanel {
    NSOpenPanel* panel = [NSOpenPanel openPanel];
    panel.allowsMultipleSelection = YES;
    panel.canChooseDirectories = NO;
    panel.canChooseFiles = YES;
    panel.title = @"Open Markdown Files";
    NSMutableArray<UTType*>* types = [NSMutableArray array];
    for (NSString* ext in @[@"md", @"markdown", @"mdown", @"mkd"]) {
        UTType* t = [UTType typeWithFilenameExtension:ext];
        if (t) [types addObject:t];
    }
    if (types.count > 0) {
        panel.allowedContentTypes = types;
    }
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK) return;
        NSMutableArray<NSString*>* paths = [NSMutableArray array];
        for (NSURL* url in panel.URLs) {
            if (url.isFileURL) [paths addObject:url.path];
        }
        [self openPaths:paths];
    }];
}

- (void)promptAndSaveTab:(NSString*)tabID docID:(NSString*)docID filename:(NSString*)filename {
    int linkedCount = goCountLinkedDocs(tabID.UTF8String, (docID ?: @"").UTF8String);
    if (linkedCount <= 0) {
        [self showSavePanelForTab:tabID docID:docID filename:filename includeLinked:NO linkedCount:0];
        return;
    }

    NSAlert* alert = [[NSAlert alloc] init];
    alert.alertStyle = NSAlertStyleInformational;
    alert.messageText = @"Download linked HTML pages too?";
    NSString* noun = linkedCount == 1 ? @"Markdown file" : @"Markdown files";
    alert.informativeText = [NSString stringWithFormat:@"This document links to %d %@. Do you want to download all linked HTML pages as well? Links between exported pages will be updated.", linkedCount, noun];
    [alert addButtonWithTitle:[NSString stringWithFormat:@"Download All (%d Pages)", linkedCount + 1]];
    [alert addButtonWithTitle:@"This Page Only"];
    [alert addButtonWithTitle:@"Cancel"];
    [alert beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response == NSAlertFirstButtonReturn) {
            dispatch_async(dispatch_get_main_queue(), ^{
                [self showSavePanelForTab:tabID docID:docID filename:filename includeLinked:YES linkedCount:linkedCount];
            });
        } else if (response == NSAlertSecondButtonReturn) {
            dispatch_async(dispatch_get_main_queue(), ^{
                [self showSavePanelForTab:tabID docID:docID filename:filename includeLinked:NO linkedCount:0];
            });
        }
    }];
}

- (void)showSavePanelForTab:(NSString*)tabID docID:(NSString*)docID filename:(NSString*)filename includeLinked:(BOOL)includeLinked linkedCount:(int)linkedCount {
    NSSavePanel* panel = [NSSavePanel savePanel];
    panel.title = includeLinked ? @"Download HTML and Linked Pages" : @"Download HTML";
    panel.nameFieldStringValue = filename.length > 0 ? filename : @"document.html";
    panel.allowedContentTypes = @[UTTypeHTML];
    panel.canCreateDirectories = YES;
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response != NSModalResponseOK || !panel.URL.isFileURL) return;
        char* errPtr = goSaveTabHTML(tabID.UTF8String, (docID ?: @"").UTF8String, panel.URL.path.UTF8String, includeLinked ? 1 : 0);
        NSString* errMsg = errPtr ? [NSString stringWithUTF8String:errPtr] : @"";
        if (errPtr) free(errPtr);
        if (errMsg.length > 0) {
            [self evalJS:[NSString stringWithFormat:@"window.__md2htmlToast && window.__md2htmlToast(%@);", jsEscapeString([@"Save failed: " stringByAppendingString:errMsg])]];
        } else {
            NSString* msg;
            if (includeLinked && linkedCount > 0) {
                NSString* noun = linkedCount == 1 ? @"page" : @"pages";
                msg = [NSString stringWithFormat:@"Saved %@ and %d linked %@", panel.URL.lastPathComponent, linkedCount, noun];
            } else {
                msg = [NSString stringWithFormat:@"Saved %@", panel.URL.lastPathComponent];
            }
            [self evalJS:[NSString stringWithFormat:@"window.__md2htmlToast && window.__md2htmlToast(%@);", jsEscapeString(msg)]];
        }
    }];
}

- (void)applyTheme:(NSString*)theme {
    if ([theme isEqualToString:@"dark"]) {
        NSApp.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
    } else if ([theme isEqualToString:@"light"]) {
        NSApp.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
    } else {
        NSApp.appearance = nil;
    }
}

- (void)menuOpenSettings:(id)sender { (void)sender; [self evalJS:@"window.__md2htmlMenuAction && window.__md2htmlMenuAction('settings');"]; }
- (void)menuOpenFiles:(id)sender { (void)sender; [self showOpenPanel]; }
- (void)menuSaveHTML:(id)sender { (void)sender; [self evalJS:@"window.__md2htmlMenuAction && window.__md2htmlMenuAction('save');"]; }
- (void)menuCloseTab:(id)sender { (void)sender; [self evalJS:@"window.__md2htmlMenuAction && window.__md2htmlMenuAction('close');"]; }
- (void)menuReloadTab:(id)sender { (void)sender; [self evalJS:@"window.__md2htmlMenuAction && window.__md2htmlMenuAction('reload');"]; }
- (void)menuRenameTab:(id)sender { (void)sender; [self evalJS:@"window.__md2htmlMenuAction && window.__md2htmlMenuAction('rename');"]; }

- (void)applicationDidFinishLaunching:(NSNotification*)notification {
    (void)notification;
    [self buildMainMenu];
    [self applyTheme:self.initialTheme];

    NSRect frame = NSMakeRect(0, 0, 1200, 800);
    NSWindowStyleMask style = NSWindowStyleMaskTitled |
                              NSWindowStyleMaskClosable |
                              NSWindowStyleMaskMiniaturizable |
                              NSWindowStyleMaskResizable;
    self.window = [[NSWindow alloc] initWithContentRect:frame
                                              styleMask:style
                                                backing:NSBackingStoreBuffered
                                                  defer:NO];
    self.window.title = @"md2html";
    self.window.minSize = NSMakeSize(720, 480);
    [self.window center];

    WKWebViewConfiguration* config = [[WKWebViewConfiguration alloc] init];
    config.websiteDataStore = [WKWebsiteDataStore nonPersistentDataStore];
    [config.userContentController addScriptMessageHandler:self name:@"md2html"];

    self.webView = [[MD2HTMLWebView alloc] initWithFrame:self.window.contentView.bounds configuration:config];
    self.webView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    self.webView.navigationDelegate = self;
    self.webView.UIDelegate = self;

    __weak typeof(self) weakSelf = self;
    self.webView.onFilesDropped = ^(NSArray<NSString*>* paths) {
        [weakSelf openPaths:paths];
    };
    self.webView.onDragActiveChanged = ^(BOOL active) {
        [weakSelf evalJS:[NSString stringWithFormat:@"window.__md2htmlDragState && window.__md2htmlDragState(%@);", active ? @"true" : @"false"]];
    };

    [self.window.contentView addSubview:self.webView];

    NSURL* url = [NSURL URLWithString:self.baseURL];
    [self.webView loadRequest:[NSURLRequest requestWithURL:url]];

    [self.window makeKeyAndOrderFront:nil];
    [NSApp activateIgnoringOtherApps:YES];
}

- (void)openLinkURLInNewTab:(NSURL*)url {
    if (!url) return;
    NSURL* base = [NSURL URLWithString:self.baseURL];
    BOOL sameScheme = base && url.scheme && [url.scheme.lowercaseString isEqualToString:base.scheme.lowercaseString];
    BOOL sameHost = base && url.host && [url.host.lowercaseString isEqualToString:base.host.lowercaseString];
    BOOL samePort = base && ((url.port == nil && base.port == nil) || (url.port != nil && [url.port isEqualToNumber:base.port]));
    if (sameScheme && sameHost && samePort) {
        NSArray<NSString*>* comps = url.pathComponents;
        NSString* tabID = nil;
        NSString* docID = nil;
        if (comps.count == 6 &&
            [comps[1] isEqualToString:@"api"] &&
            [comps[2] isEqualToString:@"tabs"] &&
            [comps[4] isEqualToString:@"linked"]) {
            tabID = comps[3];
            docID = comps[5];
        } else if (comps.count == 5 &&
                   [comps[1] isEqualToString:@"api"] &&
                   [comps[2] isEqualToString:@"tabs"] &&
                   [comps[4] isEqualToString:@"html"]) {
            tabID = comps[3];
            docID = @"";
        }
        if (tabID.length > 0) {
            char* idPtr = goOpenLinkedTab(tabID.UTF8String, (docID ?: @"").UTF8String);
            if (idPtr != NULL) {
                NSString* newTabID = [NSString stringWithUTF8String:idPtr];
                free(idPtr);
                if (newTabID.length > 0) {
                    NSString* hash = url.fragment.length > 0 ? [@"#" stringByAppendingString:url.fragment] : @"";
                    if (self.pageReady) {
                        NSString* js = [NSString stringWithFormat:@"window.__md2htmlOpenTab && window.__md2htmlOpenTab(%@, %@);",
                                        jsEscapeString(newTabID), jsEscapeString(hash)];
                        [self evalJS:js];
                    } else {
                        self.pendingActiveID = newTabID;
                    }
                    [self.window makeKeyAndOrderFront:nil];
                    [self.window makeFirstResponder:self.webView];
                }
            }
        }
        return;
    }
    if (url.isFileURL && isMarkdownPath(url.path)) {
        [self openPaths:@[url.path]];
        return;
    }
    NSString* scheme = url.scheme.lowercaseString;
    if ([scheme isEqualToString:@"http"] || [scheme isEqualToString:@"https"] || [scheme isEqualToString:@"mailto"]) {
        [[NSWorkspace sharedWorkspace] openURL:url];
    }
}

- (WKWebView*)webView:(WKWebView*)webView
createWebViewWithConfiguration:(WKWebViewConfiguration*)configuration
           forNavigationAction:(WKNavigationAction*)navigationAction
                windowFeatures:(WKWindowFeatures*)windowFeatures {
    (void)webView;
    (void)configuration;
    (void)windowFeatures;
    NSURL* url = navigationAction.request.URL;
    if (url) {
        dispatch_async(dispatch_get_main_queue(), ^{
            [self openLinkURLInNewTab:url];
        });
    }
    return nil;
}

- (void)webView:(WKWebView*)webView
decidePolicyForNavigationAction:(WKNavigationAction*)navigationAction
                decisionHandler:(void (^)(WKNavigationActionPolicy))decisionHandler {
    (void)webView;
    if (navigationAction.navigationType == WKNavigationTypeLinkActivated &&
        ((navigationAction.modifierFlags & NSEventModifierFlagCommand) != 0 || navigationAction.buttonNumber == 2) &&
        navigationAction.request.URL) {
        [self openLinkURLInNewTab:navigationAction.request.URL];
        decisionHandler(WKNavigationActionPolicyCancel);
        return;
    }
    decisionHandler(WKNavigationActionPolicyAllow);
}

- (void)webView:(WKWebView*)webView didFinishNavigation:(WKNavigation*)navigation {
    (void)webView;
    (void)navigation;
    self.pageReady = YES;
    if (self.pendingActiveID.length > 0) {
        NSString* activeID = self.pendingActiveID;
        self.pendingActiveID = nil;
        [self refreshUIWithActiveID:activeID];
    }
}

- (void)userContentController:(WKUserContentController*)userContentController
      didReceiveScriptMessage:(WKScriptMessage*)message {
    (void)userContentController;
    if (![message.body isKindOfClass:[NSDictionary class]]) return;
    NSDictionary* body = (NSDictionary*)message.body;
    NSString* action = body[@"action"];
    if ([action isEqualToString:@"openFiles"]) {
        [self showOpenPanel];
    } else if ([action isEqualToString:@"saveHTML"]) {
        NSString* tabID = [body[@"tabId"] isKindOfClass:[NSString class]] ? body[@"tabId"] : @"";
        NSString* docID = [body[@"docId"] isKindOfClass:[NSString class]] ? body[@"docId"] : @"";
        NSString* filename = [body[@"filename"] isKindOfClass:[NSString class]] ? body[@"filename"] : @"document.html";
        if (tabID.length > 0) {
            [self promptAndSaveTab:tabID docID:docID filename:filename];
        }
    } else if ([action isEqualToString:@"setTheme"]) {
        NSString* theme = [body[@"theme"] isKindOfClass:[NSString class]] ? body[@"theme"] : @"system";
        dispatch_async(dispatch_get_main_queue(), ^{
            [self applyTheme:theme];
        });
    } else if ([action isEqualToString:@"restartApp"]) {
        if (goPrepareRestart() != 0) {
            dispatch_async(dispatch_get_main_queue(), ^{
                [NSApp terminate:nil];
            });
        }
    }
}

- (void)application:(NSApplication*)application openURLs:(NSArray<NSURL*>*)urls {
    (void)application;
    NSMutableArray<NSString*>* paths = [NSMutableArray array];
    for (NSURL* url in urls) {
        if (url.isFileURL && isMarkdownPath(url.path)) {
            [paths addObject:url.path];
        }
    }
    if (paths.count > 0) {
        [self openPaths:paths];
    }
}

- (BOOL)applicationShouldHandleReopen:(NSApplication*)sender hasVisibleWindows:(BOOL)flag {
    (void)sender;
    if (!flag && self.window) {
        [self.window makeKeyAndOrderFront:nil];
    }
    return YES;
}

- (BOOL)applicationShouldTerminateAfterLastWindowClosed:(NSApplication*)sender {
    (void)sender;
    return NO;
}

@end

void runDesktopApp(const char* url, const char* initialActiveID, const char* initialTheme) {
    @autoreleasepool {
        NSApplication* app = [NSApplication sharedApplication];
        [app setActivationPolicy:NSApplicationActivationPolicyRegular];

        MD2HTMLAppDelegate* delegate = [[MD2HTMLAppDelegate alloc] init];
        delegate.baseURL = url ? [NSString stringWithUTF8String:url] : @"http://127.0.0.1/";
        if (initialActiveID && initialActiveID[0] != '\0') {
            delegate.pendingActiveID = [NSString stringWithUTF8String:initialActiveID];
        }
        if (initialTheme && initialTheme[0] != '\0') {
            delegate.initialTheme = [NSString stringWithUTF8String:initialTheme];
        } else {
            delegate.initialTheme = @"system";
        }
        app.delegate = delegate;
        [app run];
    }
}
