//go:build darwin && !ios
#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>

// Wails beta.27 has no public policy hook. Add only missing methods to its
// pinned delegate class before creating a WebView. Never overwrite upstream
// implementations: an API change must fail closed and be requalified.
static NSURL *apertureTrustedOrigin;
static unsigned int apertureRejected;
static NSURL *apertureProbeDownloadPath;
static BOOL apertureDownloadFinished;
static BOOL apertureProbeCancelDownload;
static BOOL apertureDownloadFailed;
static BOOL apertureSameOrigin(NSURL *url,NSURL *origin) {
 return url && origin && !url.user && !url.password && [url.scheme isEqualToString:origin.scheme] && [url.host isEqualToString:origin.host] && [url.port isEqualToNumber:origin.port];
}
static BOOL apertureDownloadAllows(NSURL *url,NSURL *origin) {
 if ([url.scheme isEqualToString:@"blob"]) return apertureSameOrigin([NSURL URLWithString:[url.absoluteString substringFromIndex:5]],origin);
 NSArray *parts=[url.path componentsSeparatedByString:@"/"];
 if (!apertureSameOrigin(url,origin) || url.query || url.fragment || parts.count!=5 || ![parts[1] isEqualToString:@"api"] || ![parts[2] isEqualToString:@"artifacts"] || ![parts[4] isEqualToString:@"file"]) return NO;
 NSString *identifier=parts[3];NSCharacterSet *invalid=[[NSCharacterSet characterSetWithCharactersInString:@"abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-"] invertedSet];
 return identifier.length>0 && identifier.length<=200 && [identifier rangeOfCharacterFromSet:invalid].location==NSNotFound;
}
int apertureNativeDownloadAllows(const char *value,const char *origin) {
 @autoreleasepool{return apertureDownloadAllows([NSURL URLWithString:[NSString stringWithUTF8String:value]],[NSURL URLWithString:[NSString stringWithUTF8String:origin]])?1:0;}
}
static BOOL apertureAllows(NSURL *url, NSURL *origin) {
    if (!url || !origin || url.user || url.password) return NO;
    if (![url.scheme isEqualToString:@"http"] || ![url.scheme isEqualToString:origin.scheme] ||
        ![url.host isEqualToString:origin.host] || ![url.port isEqualToNumber:origin.port]) return NO;
    // The trusted application is the root document. The practice lab, uploads,
    // API responses and target websites never become top-level shell content.
    return [url.path isEqualToString:@""] || [url.path isEqualToString:@"/"] || [url.path isEqualToString:@"/index.html"];
}
int apertureNavigationAllows(const char *value, const char *origin) {
    @autoreleasepool { return apertureAllows([NSURL URLWithString:[NSString stringWithUTF8String:value]], [NSURL URLWithString:[NSString stringWithUTF8String:origin]]) ? 1 : 0; }
}
static void apertureAction(id self, SEL selector, WKWebView *view, WKNavigationAction *action, void (^reply)(WKNavigationActionPolicy)) {
    if (action.shouldPerformDownload && apertureDownloadAllows(action.request.URL,apertureTrustedOrigin)) { reply(WKNavigationActionPolicyDownload);return; }
    BOOL allowed=action.targetFrame && action.targetFrame.isMainFrame && apertureAllows(action.request.URL,apertureTrustedOrigin);
    if (!allowed) apertureRejected++;
    reply(allowed ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}
static void apertureResponse(id self, SEL selector, WKWebView *view, WKNavigationResponse *response, void (^reply)(WKNavigationResponsePolicy)) {
    reply(response.isForMainFrame && apertureAllows(response.response.URL,apertureTrustedOrigin) ? WKNavigationResponsePolicyAllow : WKNavigationResponsePolicyCancel);
}
static WKWebView *apertureNewWindow(id self, SEL selector, WKWebView *view, WKWebViewConfiguration *config, WKNavigationAction *action, WKWindowFeatures *features) { apertureRejected++; return nil; }
static void apertureBecameDownload(id self,SEL selector,WKWebView *view,id action,WKDownload *download){download.delegate=self;}
static char apertureExportKey;
static void apertureChooseDestination(WKDownload *download,NSURL *destination,void (^reply)(NSURL *)) {
 if(!destination){reply(nil);return;}
 NSURL *directory=[[destination URLByDeletingLastPathComponent] URLByAppendingPathComponent:[@".aperture-export-" stringByAppendingString:NSUUID.UUID.UUIDString] isDirectory:YES];
 NSError *error=nil;
 if(![[NSFileManager defaultManager] createDirectoryAtURL:directory withIntermediateDirectories:NO attributes:@{NSFilePosixPermissions:@0700} error:&error]){reply(nil);return;}
 NSURL *temporary=[directory URLByAppendingPathComponent:@"export"];
 objc_setAssociatedObject(download,&apertureExportKey,@{@"destination":destination,@"temporary":temporary,@"directory":directory},OBJC_ASSOCIATION_RETAIN_NONATOMIC);
 reply(temporary);
}
static void apertureDownloadDestination(id self,SEL selector,WKDownload *download,NSURLResponse *response,NSString *suggested,void (^reply)(NSURL *)) {
 if([response isKindOfClass:[NSHTTPURLResponse class]]){NSInteger status=[(NSHTTPURLResponse *)response statusCode];if(status!=200 && status!=206){reply(nil);return;}}
 if(apertureProbeCancelDownload){reply(nil);return;}
 if(apertureProbeDownloadPath){apertureChooseDestination(download,apertureProbeDownloadPath,reply);return;}
 NSSavePanel *panel=[NSSavePanel savePanel];panel.title=@"Save Aperture export";panel.nameFieldStringValue=suggested.lastPathComponent ?: @"Aperture export";
 [panel beginWithCompletionHandler:^(NSModalResponse result){apertureChooseDestination(download,result==NSModalResponseOK?panel.URL:nil,reply);}];
}
static void apertureDownloadRedirect(id self,SEL selector,WKDownload *download,NSHTTPURLResponse *response,NSURLRequest *request,void (^reply)(WKDownloadRedirectPolicy)) {
 reply(apertureDownloadAllows(request.URL,apertureTrustedOrigin)?WKDownloadRedirectPolicyAllow:WKDownloadRedirectPolicyCancel);
}
static void apertureDownloadDidFinish(id self,SEL selector,WKDownload *download){
 NSDictionary *files=objc_getAssociatedObject(download,&apertureExportKey);NSFileManager *manager=[NSFileManager defaultManager];NSError *error=nil;
 if(files){
  [manager setAttributes:@{NSFilePosixPermissions:@0600} ofItemAtPath:[files[@"temporary"] path] error:&error];
  if(!error){
   if([manager fileExistsAtPath:[files[@"destination"] path]]) [manager replaceItemAtURL:files[@"destination"] withItemAtURL:files[@"temporary"] backupItemName:nil options:0 resultingItemURL:nil error:&error];
   else [manager moveItemAtURL:files[@"temporary"] toURL:files[@"destination"] error:&error];
  }
  [manager removeItemAtURL:files[@"directory"] error:nil];
 }
 apertureDownloadFinished=files!=nil && error==nil;
 if(error && !apertureProbeDownloadPath){NSAlert *alert=[[NSAlert alloc] init];alert.messageText=@"The export could not be saved";alert.informativeText=@"Choose a writable folder and try exporting again.";[alert runModal];[alert release];}
 objc_setAssociatedObject(download,&apertureExportKey,nil,OBJC_ASSOCIATION_RETAIN_NONATOMIC);
}
static void apertureDownloadDidFail(id self,SEL selector,WKDownload *download,NSError *error,NSData *resumeData){
 apertureDownloadFailed=YES;NSDictionary *files=objc_getAssociatedObject(download,&apertureExportKey);
 if(files)[[NSFileManager defaultManager] removeItemAtURL:files[@"directory"] error:nil];
 objc_setAssociatedObject(download,&apertureExportKey,nil,OBJC_ASSOCIATION_RETAIN_NONATOMIC);
}
int apertureInstallNavigationBoundary(const char *origin) {
    @autoreleasepool {
        Class delegate=NSClassFromString(@"WebviewWindowDelegate");
        if (!delegate) return 0;
        SEL action=@selector(webView:decidePolicyForNavigationAction:decisionHandler:);
        SEL response=@selector(webView:decidePolicyForNavigationResponse:decisionHandler:);
        SEL popup=@selector(webView:createWebViewWithConfiguration:forNavigationAction:windowFeatures:);
        SEL downloadAction=@selector(webView:navigationAction:didBecomeDownload:);
        SEL downloadResponse=@selector(webView:navigationResponse:didBecomeDownload:);
        SEL destination=@selector(download:decideDestinationUsingResponse:suggestedFilename:completionHandler:);
        SEL redirect=@selector(download:willPerformHTTPRedirection:newRequest:decisionHandler:);
        SEL finished=@selector(downloadDidFinish:);
        SEL failed=@selector(download:didFailWithError:resumeData:);
        if (class_getInstanceMethod(delegate,action) || class_getInstanceMethod(delegate,response) || class_getInstanceMethod(delegate,popup) || class_getInstanceMethod(delegate,downloadAction) || class_getInstanceMethod(delegate,downloadResponse) || class_getInstanceMethod(delegate,destination) || class_getInstanceMethod(delegate,redirect) || class_getInstanceMethod(delegate,finished) || class_getInstanceMethod(delegate,failed)) return 0;
        apertureTrustedOrigin=[[NSURL URLWithString:[NSString stringWithUTF8String:origin]] retain];
        if (!apertureAllows(apertureTrustedOrigin,apertureTrustedOrigin)) return 0;
        return class_addMethod(delegate,action,(IMP)apertureAction,"v@:@@@?") &&
               class_addMethod(delegate,response,(IMP)apertureResponse,"v@:@@@?") &&
               class_addMethod(delegate,popup,(IMP)apertureNewWindow,"@@:@@@@") &&
               class_addMethod(delegate,downloadAction,(IMP)apertureBecameDownload,"v@:@@@") &&
               class_addMethod(delegate,downloadResponse,(IMP)apertureBecameDownload,"v@:@@@") &&
               class_addMethod(delegate,destination,(IMP)apertureDownloadDestination,"v@:@@@@?") &&
               class_addMethod(delegate,redirect,(IMP)apertureDownloadRedirect,"v@:@@@@?") &&
               class_addMethod(delegate,finished,(IMP)apertureDownloadDidFinish,"v@:@") &&
               class_addMethod(delegate,failed,(IMP)apertureDownloadDidFail,"v@:@@@");
    }
}

// Execute policy checks through a real WKWebView in the exact packaged binary.
// The caller supplies an isolated loopback fixture; no user profile is opened.
static void aperturePump(double seconds) {
    NSDate *end=[NSDate dateWithTimeIntervalSinceNow:seconds];
    while ([end timeIntervalSinceNow]>0) [[NSRunLoop currentRunLoop] runMode:NSDefaultRunLoopMode beforeDate:[NSDate dateWithTimeIntervalSinceNow:0.02]];
}
static BOOL apertureScript(WKWebView *view, NSString *script) {
    __block BOOL done=NO, success=NO;
    [view evaluateJavaScript:script completionHandler:^(id result,NSError *error){success=error==nil;done=YES;}];
    for(int i=0;i<250&&!done;i++) aperturePump(0.02);
    return done&&success;
}
int apertureProbeNavigationBoundary(const char *origin,const char *external,const char *downloadPath) {
    @autoreleasepool {
        if (![NSThread isMainThread]) return -1;
        [NSApplication sharedApplication];
        WKWebViewConfiguration *config=[[WKWebViewConfiguration alloc] init];
        WKWebView *view=[[WKWebView alloc] initWithFrame:NSMakeRect(0,0,400,300) configuration:config];
        id delegate=[[NSClassFromString(@"WebviewWindowDelegate") alloc] init];
        view.navigationDelegate=delegate;view.UIDelegate=delegate;
        NSString *local=[NSString stringWithUTF8String:origin],*remote=[NSString stringWithUTF8String:external];
        [view loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:local]]];
        for(int i=0;i<500&&(view.loading||!view.URL);i++) aperturePump(0.02);
        if (![view.URL.host isEqualToString:apertureTrustedOrigin.host] || !apertureScript(view,@"document.title==='Aperture navigation fixture'")) return -2;
        NSArray *scripts=@[
            [NSString stringWithFormat:@"location.href='%@'",remote],
            [NSString stringWithFormat:@"var f=document.createElement('form');f.action='%@';document.body.append(f);f.submit()",remote],
            [NSString stringWithFormat:@"window.open('%@','_blank');void 0",remote],
            @"location.href='/lab'",
            @"location.href='/?redirect=1'",
            [NSString stringWithFormat:@"var x=document.createElement('a');x.href='%@';x.download='external.json';document.body.append(x);x.click();void 0",remote]
        ];
        for(NSString *script in scripts) {
            unsigned int before=apertureRejected;
            if (!apertureScript(view,script)) return -3;
            for(int i=0;i<250&&apertureRejected==before;i++) aperturePump(0.02);
            if (apertureRejected==before) return -4;
        }
        unsigned int before=apertureRejected;
        [view loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:remote]]];
        for(int i=0;i<250&&apertureRejected==before;i++) aperturePump(0.02);
        BOOL pass=apertureRejected>before;
        apertureProbeDownloadPath=[[NSURL fileURLWithPath:[NSString stringWithUTF8String:downloadPath]] retain];apertureDownloadFinished=NO;
        if (!apertureScript(view,@"var a=document.createElement('a');a.href='/api/artifacts/fixture/file';a.download='fixture.json';document.body.append(a);a.click();void 0")) return -6;
        for(int i=0;i<500&&!apertureDownloadFinished;i++) aperturePump(0.02);
        pass=pass&&apertureDownloadFinished;
        [apertureProbeDownloadPath release];apertureProbeDownloadPath=[[NSURL fileURLWithPath:[[NSString stringWithUTF8String:downloadPath] stringByAppendingString:@".blob"]] retain];apertureDownloadFinished=NO;
        if (!apertureScript(view,@"var b=document.createElement('a');b.href=URL.createObjectURL(new Blob(['exact blob payload'],{type:'text/plain'}));b.download='config.json';document.body.append(b);b.click();void 0")) return -7;
        for(int i=0;i<500&&!apertureDownloadFinished;i++) aperturePump(0.02);
        pass=pass&&apertureDownloadFinished;
        [apertureProbeDownloadPath release];apertureProbeDownloadPath=nil;
        apertureProbeCancelDownload=YES;apertureDownloadFailed=NO;apertureDownloadFinished=NO;
        if (!apertureScript(view,@"a.click();void 0")) return -8;
        for(int i=0;i<500&&!apertureDownloadFailed;i++) aperturePump(0.02);
        pass=pass&&apertureDownloadFailed&&!apertureDownloadFinished;apertureProbeCancelDownload=NO;
        apertureDownloadFailed=NO;apertureDownloadFinished=NO;
        if(!apertureScript(view,@"a.href='/api/artifacts/missing/file';a.click();void 0")) return -9;
        for(int i=0;i<500&&!apertureDownloadFailed;i++) aperturePump(0.02);
        pass=pass&&apertureDownloadFailed&&!apertureDownloadFinished;
        [view stopLoading];view.navigationDelegate=nil;view.UIDelegate=nil;
        [view release];[delegate release];[config release];
        return pass ? (int)apertureRejected : -5;
    }
}
