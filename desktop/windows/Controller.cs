using System;
using System.Diagnostics;
using System.IO;
using System.Text.RegularExpressions;
using System.Threading.Tasks;

namespace Aperture
{
    // The existing Go executable owns all workspace, browser and API state.
    // Its launch URL travels only over this child's redirected stdout.
    internal sealed class Controller : IDisposable
    {
        private readonly Process process;
        private bool started;
        private bool ready;
        private volatile string problem = "The local service could not start. Check the workspace and port.";

        public Controller(string workspace)
        {
            string runtime = Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "runtime");
            string assets = Path.Combine(runtime, "dist");
            string exe = Path.Combine(runtime, "aperture.exe");
            if (!File.Exists(exe) || !File.Exists(Path.Combine(assets, "index.html")))
                throw new InvalidOperationException("Extract the entire Aperture ZIP before opening the application.");

            var info = new ProcessStartInfo(exe, "serve --exit-on-stdin-close") {
                WorkingDirectory = runtime,
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardInput = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true
            };
            info.EnvironmentVariables.Remove("APERTURE_UI_SECRET");
            info.EnvironmentVariables["APERTURE_DATA_DIR"] = workspace;
            info.EnvironmentVariables["APERTURE_ASSET_DIR"] = assets;
            process = new Process { StartInfo = info };
            process.ErrorDataReceived += (_, e) => {
                string line = e.Data ?? "";
                if (line.Contains("already open") || line.Contains("workspace_in_use"))
                    problem = "Another process owns this workspace. Close it before reopening Aperture.";
                else if (line.Contains("bind:") || line.Contains("listen tcp"))
                    problem = "The Aperture port is occupied. Close the other service or select another APERTURE_PORT.";
                else if (line.Contains("private") || line.Contains("NTFS"))
                    problem = "Aperture needs a private workspace on a local NTFS drive. Check folder permissions.";
            };
        }

        public void Watch(System.ComponentModel.ISynchronizeInvoke owner, Action onExit)
        {
            process.SynchronizingObject = owner;
            process.Exited += (_, __) => onExit();
            process.EnableRaisingEvents = true;
        }

        public void StopWatching()
        {
            if (started) process.EnableRaisingEvents = false;
        }

        public async Task<Uri> StartAsync()
        {
            started = process.Start();
            if (!started) throw new InvalidOperationException(problem);
            process.BeginErrorReadLine();
            var output = process.StandardOutput.ReadLineAsync();
            if (await Task.WhenAny(output, Task.Delay(TimeSpan.FromSeconds(60))) != output)
                throw new InvalidOperationException("The local service did not finish starting. Close Aperture and try again.");

            var line = await output;
            if (line == null)
            {
                // Allow the asynchronous stderr handler to classify a startup failure.
                await Task.Run(() => { if (process.WaitForExit(2000)) process.WaitForExit(); });
                throw new InvalidOperationException(problem);
            }
            const string prefix = "Open Aperture: ";
            if (!line.StartsWith(prefix, StringComparison.Ordinal) ||
                !Uri.TryCreate(line.Substring(prefix.Length), UriKind.Absolute, out var url) ||
                url.Scheme != "http" || url.Host != "127.0.0.1" || url.Port <= 0 ||
                url.UserInfo.Length != 0 || url.PathAndQuery != "/" ||
                !Regex.IsMatch(url.Fragment, @"\A#bootstrap=[a-f0-9]{64}\z"))
                throw new InvalidOperationException(problem);
            ready = true;
            return url;
        }

        public void Dispose()
        {
            try
            {
                if (!started || process.HasExited) return;
                // Wait for normal Go shutdown, including live browser cleanup and the SQLite lock.
                process.StandardInput.Close();
                if (!process.WaitForExit(45000) || (ready && process.ExitCode != 0))
                    throw new InvalidOperationException("The workspace did not confirm a clean shutdown. Keep its data intact and check the running applications before retrying.");
            }
            finally { process.Dispose(); }
        }
    }
}
