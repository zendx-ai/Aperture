# ADR 0012 · A Windows WebView2 window for the shared workspace

Status: accepted

Date: 2026-12-28

## Context

The original [desktop decision](0001-wails-go-runtime.md) put state, browser ownership and agent operations in Go. The trusted desktop must keep target websites, practice documents and API responses outside the app window. Our pinned Wails release does not expose a cancellable navigation event to the application on Windows. Its non-Mac guard deliberately refuses to open the workspace.

## Decision

Keep the Go controller and the same compiled React UI on both platforms. On Windows x64, use a small WinForms window with [Microsoft's WebView2 SDK](https://www.nuget.org/packages/Microsoft.Web.WebView2/1.0.4443.33). The public managed SDK exposes cancellable top-level navigation, frame, popup and download events. This avoids a fork of Wails or a private dependency on its WebView2 controller layout. The Mac app continues to use Wails and its WebKit guard.

The Windows application launches the same executable shipped in the Windows CLI download. It starts the service with a private workspace and an executable-relative asset directory. The process reads the local launch URL through a redirected pipe. The shell installs its [navigation policy](../../desktop/windows/Navigation.cs) before opening the URL. The service closes when its parent closes the input pipe, including after an unexpected parent exit. A failed cleanup remains visible and keeps the profile reserved when the application cannot prove the browser has exited.

Use a local NTFS directory under the current user's local application data. Keep the WebView2 user data separate from saved browsing profiles. Validate Windows access control lists and use Windows locks and write-through file publication. Preserve the existing Unix permission checks.

## Consequences

A Windows developer build requires a .NET Framework 4.8 targeting pack, a compatible .NET SDK and the WebView2 package. End users need the WebView2 Evergreen Runtime. The desktop ZIP must be extracted in full. The shell and controller must ship together and agree on the product revision. The release job tests the two packaged downloads on Windows, including a private workspace with spaces in the path and a controlled Chrome session. This evidence does not qualify Windows on ARM or enterprise signing.

The [release guide](../RELEASE.md) covers packaging, validation and the separate signing requirements.
