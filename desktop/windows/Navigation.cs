using System;
using System.Diagnostics;
using System.Text.RegularExpressions;
using Microsoft.Web.WebView2.Core;

namespace Aperture
{
    internal sealed class Navigation
    {
        private readonly Uri origin;

        public Navigation(Uri launch)
        {
            origin = new Uri(launch.GetLeftPart(UriPartial.Authority));
        }

        private bool Local(Uri uri) =>
            uri.Scheme == origin.Scheme && uri.Host == origin.Host &&
            uri.Port == origin.Port && uri.UserInfo.Length == 0;

        internal bool AllowsDocument(string address) =>
            Uri.TryCreate(address, UriKind.Absolute, out var uri) && Local(uri) &&
            (uri.AbsolutePath == "/" || uri.AbsolutePath == "/index.html");

        internal bool AllowsDownload(string address)
        {
            bool blob = address.StartsWith("blob:", StringComparison.Ordinal);
            if (!Uri.TryCreate(blob ? address.Substring(5) : address, UriKind.Absolute, out var uri) ||
                !Local(uri) || uri.Query.Length != 0 || uri.Fragment.Length != 0)
                return false;
            return blob || Regex.IsMatch(uri.AbsolutePath, @"\A/api/artifacts/[A-Za-z0-9_-]{1,200}/file\z");
        }

        internal bool AllowsStream(string address) =>
            Uri.TryCreate(address, UriKind.Absolute, out var uri) && uri.Scheme == "ws" &&
            uri.Host == origin.Host && uri.Port == origin.Port && uri.UserInfo.Length == 0 &&
            uri.Query.Length == 0 && uri.Fragment.Length == 0 &&
            Regex.IsMatch(uri.AbsolutePath, @"\A/api/sessions/[A-Za-z0-9_-]{1,200}/screencast\z");

        public void Install(CoreWebView2 view, CoreWebView2Environment environment)
        {
            view.Settings.AreHostObjectsAllowed = false;
            view.Settings.IsWebMessageEnabled = false;
            view.Settings.AreDevToolsEnabled = false;
            view.Settings.IsStatusBarEnabled = false;
            view.Settings.IsBuiltInErrorPageEnabled = false;
            view.Settings.IsPasswordAutosaveEnabled = false;
            view.Settings.IsGeneralAutofillEnabled = false;
            // A request may already be in flight when NavigationStarting is
            // canceled. Decline it at the resource boundary as well.
            view.AddWebResourceRequestedFilter("*", CoreWebView2WebResourceContext.All);
            view.WebResourceRequested += (_, e) => {
                var address = e.Request.Uri;
                if (e.ResourceContext == CoreWebView2WebResourceContext.Websocket && AllowsStream(address))
                    return;
                if (AllowsDownload(address)) return;
                if (Uri.TryCreate(address, UriKind.Absolute, out var url) && Local(url) &&
                    (e.ResourceContext != CoreWebView2WebResourceContext.Document || AllowsDocument(address)))
                    return;
                e.Response = environment.CreateWebResourceResponse(null, 403, "Blocked",
                    "Content-Type: text/plain\r\nCache-Control: no-store");
            };
            view.NavigationStarting += (_, e) => e.Cancel = !AllowsDocument(e.Uri);
            view.FrameNavigationStarting += (_, e) => e.Cancel = true;
            view.NewWindowRequested += (_, e) => {
                e.Handled = true;
                // A clicked external link goes to the user's default browser.
                // Never attach a second WebView or send a local bootstrap to it.
                if (!e.IsUserInitiated || !Uri.TryCreate(e.Uri, UriKind.Absolute, out var target) ||
                    (target.Scheme != "https" && target.Scheme != "http") ||
                    target.UserInfo.Length != 0 || Local(target))
                    return;
                try { Process.Start(new ProcessStartInfo(target.AbsoluteUri) { UseShellExecute = true }); }
                catch (System.ComponentModel.Win32Exception) {
                    view.ExecuteScriptAsync("window.dispatchEvent(new CustomEvent('aperture:notice',{detail:'The link could not be opened in your browser.'}))");
                }
            };
            view.LaunchingExternalUriScheme += (_, e) => e.Cancel = true;
            view.DownloadStarting += (_, e) => {
                if (!AllowsDownload(e.DownloadOperation.Uri)) e.Cancel = true;
            };
        }
    }
}
