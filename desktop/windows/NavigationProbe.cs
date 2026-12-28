using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;
using System;
using System.Collections.Generic;
using System.IO;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Forms;

namespace Aperture
{
    // Exercise the packaged event handlers without opening a user's workspace.
    internal static class NavigationProbe
    {
        public static int Run()
        {
            var cache = Path.Combine(Path.GetTempPath(), "Aperture check " + Guid.NewGuid().ToString("N"));
            int result = 10;
            using (var window = new Form { Text = "Aperture navigation check" })
            using (var view = new WebView2 { Dock = DockStyle.Fill })
            {
                window.Controls.Add(view);
                window.Shown += async (_, __) => {
                    try
                    {
                        var environment = await CoreWebView2Environment.CreateAsync(null, cache);
                        await view.EnsureCoreWebView2Async(environment);
                        using (var local = new Fixture(true))
                        using (var other = new Fixture(false))
                            result = await Check(environment, view.CoreWebView2, local, other, cache);
                    }
                    catch (Exception) { result = 11; }
                    finally { window.Close(); }
                };
                Application.Run(window);
            }
            try { if (Directory.Exists(cache)) Directory.Delete(cache, true); }
            catch (IOException) { } // WebView2 might still be closing its cache.
            catch (UnauthorizedAccessException) { }
            return result;
        }

        private static async Task<int> Check(CoreWebView2Environment environment, CoreWebView2 view,
                                              Fixture local, Fixture other, string cache)
        {
            string root = local.Url;
            var policy = new Navigation(new Uri(root));
            if (!policy.AllowsDocument(root + "#workspace") || policy.AllowsDocument(root + "lab") ||
                policy.AllowsDocument(other.Url) || policy.AllowsDocument("file:///test") ||
                !policy.AllowsDownload(root + "api/artifacts/test_1/file") ||
                policy.AllowsDownload(root + "api/artifacts/test/file?query") ||
                !policy.AllowsDownload("blob:" + root + "example") ||
                policy.AllowsDownload("blob:" + other.Url + "example"))
                return 12;

            var socket = "ws" + root.Substring("http".Length) + "api/sessions/example/screencast";
            if (!policy.AllowsStream(socket) || policy.AllowsStream(socket + "?extra=1") ||
                policy.AllowsStream(socket.Replace("screencast", "other")) ||
                policy.AllowsStream(socket.Replace(new Uri(root).Authority, new Uri(other.Url).Authority)))
                return 24;
            bool loaded = false, popup = false, frame = false;
            var rejected = new HashSet<ulong>();
            var settled = new HashSet<ulong>();
            policy.Install(view, environment);
            view.NavigationStarting += (_, e) => { if (e.Cancel) rejected.Add(e.NavigationId); };
            view.FrameNavigationStarting += (_, e) => frame |= e.Cancel;
            view.NewWindowRequested += (_, e) => popup |= e.Handled;
            view.NavigationCompleted += (_, e) => {
                loaded |= e.IsSuccess;
                if (rejected.Contains(e.NavigationId) && !e.IsSuccess) settled.Add(e.NavigationId);
            };
            view.Navigate(root);
            if (!await Until(() => loaded)) return 13;
            // Verify that a real connection attempt reaches the local stream
            // route. This fixture counts the upgrade without serving frames.
            await view.ExecuteScriptAsync("window.localStream = new WebSocket('" + socket + "')");
            if (!await Until(() => local.UpgradeRequests > 0)) return 25;
            await view.ExecuteScriptAsync("window.open('/lab');const f=document.createElement('iframe');f.src='/lab';document.body.append(f)");
            if (!await Until(() => popup)) return 14;
            if (!await Until(() => frame)) return 15;
            await view.ExecuteScriptAsync("location.assign('/lab')");
            if (!await Until(() => settled.Count == 1)) return 16;
            view.Navigate(other.Url);
            if (!await Until(() => settled.Count == 2)) return 17;
            if (view.Source != root) return 18;
            if (await view.ExecuteScriptAsync("document.body.innerText.trim() === 'Local shell'") != "true") return 19;

            var destination = Path.Combine(cache, "probe.txt");
            view.DownloadStarting += (_, e) => {
                if (e.Cancel) return;
                e.Handled = true;
                e.ResultFilePath = destination;
            };
            await view.ExecuteScriptAsync("const a=document.createElement('a');a.download='probe.txt';a.href=URL.createObjectURL(new Blob(['example']));a.click()");
            if (!await Until(() => File.Exists(destination) && new FileInfo(destination).Length == 7)) return 20;
            if (File.ReadAllText(destination) != "example") return 21;
            // Count actual HTTP requests, not the resource events used to block them.
            if (local.Unexpected != 0) return 22;
            if (other.Unexpected != 0) return 23;
            return 0;
        }

        private static async Task<bool> Until(Func<bool> complete)
        {
            for (int i = 0; i < 100 && !complete(); i++) await Task.Delay(100);
            return complete();
        }

        private sealed class Fixture : IDisposable
        {
            private readonly TcpListener listener = new TcpListener(IPAddress.Loopback, 0);
            private readonly bool local;
            public readonly string Url;
            public int Unexpected;
            public int UpgradeRequests;

            public Fixture(bool local)
            {
                this.local = local;
                listener.Start();
                Url = "http://127.0.0.1:" + ((IPEndPoint)listener.LocalEndpoint).Port + "/";
                _ = Listen();
            }

            private async Task Listen()
            {
                try
                {
                    while (true)
                    {
                        var client = await listener.AcceptTcpClientAsync().ConfigureAwait(false);
                        _ = Reply(client);
                    }
                }
                catch (ObjectDisposedException) { }
                catch (SocketException) { }
            }

            private async Task Reply(TcpClient client)
            {
                using (client)
                try
                {
                    var stream = client.GetStream();
                    using (var reader = new StreamReader(stream, Encoding.ASCII))
                    {
                        var line = await reader.ReadLineAsync().ConfigureAwait(false);
                        if (line == null) return;
                        if (local && line.StartsWith("GET /api/sessions/example/screencast HTTP/"))
                            Interlocked.Increment(ref UpgradeRequests);
                        else if (!local || !(line.StartsWith("GET / HTTP/") || line.StartsWith("GET /favicon.ico HTTP/")))
                            Interlocked.Increment(ref Unexpected);
                        while (!string.IsNullOrEmpty(await reader.ReadLineAsync().ConfigureAwait(false))) { }
                        var bytes = Encoding.ASCII.GetBytes("HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nConnection: close\r\n\r\n<!doctype html><body>Local shell</body>");
                        await stream.WriteAsync(bytes, 0, bytes.Length).ConfigureAwait(false);
                    }
                }
                catch (IOException) { } // A canceled request may close the socket.
            }

            public void Dispose() { listener.Stop(); }
        }
    }
}
