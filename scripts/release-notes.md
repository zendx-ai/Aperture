Aperture is a local browser workspace for people and agents. Use **Practice workspace** to explore saved profiles, multiple windows and repeatable collections with local sample data.

### Choose a download

| Platform | Desktop application | CLI and local web app |
| --- | --- | --- |
| Windows x64 | [Windows desktop ZIP](https://github.com/@REPO@/releases/download/@TAG@/Aperture-@VERSION@-Windows-x64-unsigned.zip) | [Windows CLI](https://github.com/@REPO@/releases/download/@TAG@/aperture-@VERSION@-windows-amd64.zip) |
| macOS 15+ on Intel | [Intel Mac desktop ZIP](https://github.com/@REPO@/releases/download/@TAG@/Aperture-@VERSION@-macOS-Intel-unsigned.zip) | [Intel Mac CLI](https://github.com/@REPO@/releases/download/@TAG@/aperture-@VERSION@-darwin-amd64.tar.gz) |
| macOS on Apple silicon | — | [Apple silicon CLI](https://github.com/@REPO@/releases/download/@TAG@/aperture-@VERSION@-darwin-arm64.tar.gz) |
| Linux | — | [amd64](https://github.com/@REPO@/releases/download/@TAG@/aperture-@VERSION@-linux-amd64.tar.gz) · [arm64](https://github.com/@REPO@/releases/download/@TAG@/aperture-@VERSION@-linux-arm64.tar.gz) |

**Both desktop applications are unsigned developer previews.** The macOS app is unnotarized. Check the [SHA-256 sums](https://github.com/@REPO@/releases/download/@TAG@/SHA256SUMS.txt) before using a download.

### Start on Windows

1. Extract the **Windows desktop ZIP** in full.
2. Open **Aperture.exe** in the extracted **Aperture** folder. Leave the DLLs and `runtime` folder beside it.
3. Choose **Practice workspace**. A compatible Google Chrome installation is required for browser sessions.

The Windows desktop uses .NET Framework 4.8 and the Microsoft Edge WebView2 Evergreen Runtime. Its default workspace is `%LOCALAPPDATA%\Aperture\workspace` on local NTFS storage. Back up the workspace while the app is closed before upgrading.

### Use the CLI

Extract the entire CLI archive, including `dist/` and the two agent skills under `.agents/skills/`. Run `./aperture serve` on macOS or Linux or `.\aperture.exe serve` in Windows PowerShell from the extracted directory. Open the local link printed in the terminal and keep it private.

![Aperture desktop with two profiles matching an example email](https://raw.githubusercontent.com/@REPO@/@TAG@/docs/assets/website-accounts.jpg)

[Getting started](https://github.com/@REPO@/blob/@TAG@/docs/guide.md) · [Agent setup](https://github.com/@REPO@/blob/@TAG@/docs/agents-setup.md) · [Platform support](https://github.com/@REPO@/blob/@TAG@/docs/SUPPORT.md) · [Release notes and checks](https://github.com/@REPO@/blob/@TAG@/docs/VALIDATION.md) · [License](https://github.com/@REPO@/blob/@TAG@/LICENSE)
