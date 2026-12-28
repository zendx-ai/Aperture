using System;
using System.Drawing;
using System.IO;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Forms;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

namespace Aperture
{
    internal static class Program
    {
        [STAThread]
        public static int Main(string[] args)
        {
            Application.EnableVisualStyles();
            Application.SetCompatibleTextRenderingDefault(false);
            if (args.Length == 1 && args[0] == "--verify-navigation-boundary")
                return NavigationProbe.Run();
            try
            {
                var data = Environment.GetEnvironmentVariable("APERTURE_DATA_DIR");
                var workspace = Path.GetFullPath(string.IsNullOrWhiteSpace(data)
                    ? Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "Aperture", "workspace")
                    : data);
                var key = Encoding.UTF8.GetBytes(workspace.TrimEnd('\\').ToUpperInvariant());
                string id;
                using (var hash = SHA256.Create())
                    id = @"Local\Aperture-" + BitConverter.ToString(hash.ComputeHash(key));
                using (var owner = new Mutex(false, id))
                {
                    if (!AcquireOrActivate(owner, id)) return 0;
                    try
                    {
                        // Stop accepting focus requests before shutting down Go.
                        // An immediate restart waits for the workspace lock.
                        using (var controller = new Controller(workspace))
                        using (var activate = new EventWaitHandle(false, EventResetMode.AutoReset, id + "-activate"))
                        using (var window = new WorkspaceWindow(controller, workspace, activate))
                        {
                            Application.Run(window);
                            return window.Failed ? 1 : 0;
                        }
                    }
                    finally { owner.ReleaseMutex(); }
                }
            }
            catch (Exception error)
            {
                MessageBox.Show(error is InvalidOperationException ? error.Message : "Check the extracted files and the workspace location.",
                    "Aperture could not complete the operation", MessageBoxButtons.OK, MessageBoxIcon.Error);
                return 1;
            }
        }

        private static bool AcquireOrActivate(Mutex owner, string id)
        {
            for (int i = 0; i < 500; i++)
            {
                try { if (owner.WaitOne(100)) return true; }
                catch (AbandonedMutexException) { return true; }
                if (EventWaitHandle.TryOpenExisting(id + "-activate", out var wake))
                {
                    using (wake) wake.Set();
                    return false;
                }
            }
            throw new InvalidOperationException("Aperture is still closing. Wait for the workspace to finish, then try again.");
        }
    }

    internal sealed class WorkspaceWindow : Form
    {
        private readonly Controller controller;
        private readonly string workspace;
        private readonly EventWaitHandle activate;
        private readonly Label status = new Label { Dock = DockStyle.Fill, TextAlign = ContentAlignment.MiddleCenter, Text = "Opening Aperture…" };
        private RegisteredWaitHandle activation;
        private WebView2 view;
        public bool Failed { get; private set; }

        internal WorkspaceWindow(Controller owner, string path, EventWaitHandle wake)
        {
            controller = owner;
            workspace = path;
            activate = wake;
            Text = "Opening Aperture…";
            Icon = Icon.ExtractAssociatedIcon(Application.ExecutablePath);
            Font = SystemFonts.MessageBoxFont;
            StartPosition = FormStartPosition.CenterScreen;
            MinimumSize = new Size(860, 620);
            var desktop = Screen.PrimaryScreen.WorkingArea;
            Size = new Size(Math.Min(1440, desktop.Width), Math.Min(940, desktop.Height));
            Controls.Add(status);
        }

        protected override async void OnShown(EventArgs e)
        {
            base.OnShown(e);
            var ui = SynchronizationContext.Current;
            activation = ThreadPool.RegisterWaitForSingleObject(activate, (_, __) => ui.Post(state => {
                if (IsDisposed) return;
                if (WindowState == FormWindowState.Minimized) WindowState = FormWindowState.Normal;
                Activate();
            }, null), null, Timeout.Infinite, false);
            try
            {
                CoreWebView2Environment.GetAvailableBrowserVersionString();
                var url = await controller.StartAsync();
                if (IsDisposed) return;
                controller.Watch(this, () => Failure("The local service stopped. Close and reopen Aperture to reconnect."));
                // The service has already created and verified the private workspace.
                var environment = await CoreWebView2Environment.CreateAsync(null, Path.Combine(workspace, "desktop-webview"));
                if (IsDisposed || Failed) return;
                view = new WebView2 { Dock = DockStyle.Fill, AllowExternalDrop = false };
                Controls.Add(view);
                await view.EnsureCoreWebView2Async(environment);
                if (IsDisposed || Failed) return;
                var core = view.CoreWebView2;
                new Navigation(url).Install(core, environment);
                core.ProcessFailed += (_, args) => {
                    if (args.ProcessFailedKind == CoreWebView2ProcessFailedKind.BrowserProcessExited ||
                        args.ProcessFailedKind == CoreWebView2ProcessFailedKind.RenderProcessExited)
                        Failure("The desktop view stopped. Close and reopen Aperture.");
                };
                core.Navigate(url.AbsoluteUri);
                await WaitForWorkspace(core);
            }
            catch (WebView2RuntimeNotFoundException)
            {
                Failure("Install Microsoft Edge WebView2 Runtime (Evergreen, x64), then reopen Aperture.");
            }
            catch (InvalidOperationException error) { Failure(error.Message); }
            catch (Exception) { Failure("Check the WebView2 Runtime and the files in the extracted folder."); }
        }

        private async Task WaitForWorkspace(CoreWebView2 core)
        {
            const string ready = "location.hash === '' && !!document.querySelector('.rail-status .status-dot.live')";
            for (int i = 0; i < 450 && !IsDisposed && !Failed; i++)
            {
                await Task.Delay(100);
                if (IsDisposed || Failed) return;
                if (await core.ExecuteScriptAsync(ready) != "true") continue;
                if (IsDisposed || Failed) return;
                Text = "Aperture";
                status.Visible = false;
                view.BringToFront();
                view.Focus();
                return;
            }
            Failure("The desktop could not load the local workspace. Close the app, then check the extracted files and try again.");
        }

        private void Failure(string reason)
        {
            if (IsDisposed || Failed) return;
            Failed = true;
            Text = "Aperture could not start";
            if (view != null) view.Visible = false;
            status.Text = reason;
            status.Visible = true;
            status.BringToFront();
        }

        protected override void OnFormClosed(FormClosedEventArgs e)
        {
            activation?.Unregister(null);
            activate.Dispose();
            controller.StopWatching();
            base.OnFormClosed(e);
        }
    }
}
