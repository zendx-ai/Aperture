# Only the disposable Windows runner installs a missing WebView2 Runtime.
$ErrorActionPreference = 'Stop'

function Get-ApertureWebViewVersion {
    $key = 'Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}'
    foreach ($base in @('HKLM:\SOFTWARE\WOW6432Node', 'HKCU:\Software')) {
        $version = Get-ItemPropertyValue -Path "$base\$key" -Name pv -ErrorAction SilentlyContinue
        if ($version -and $version -ne '0.0.0.0') { return $version }
    }
}

$chrome = @($env:ProgramFiles, ${env:ProgramFiles(x86)}, $env:LOCALAPPDATA) |
    ForEach-Object { Join-Path $_ 'Google\Chrome\Application\chrome.exe' } |
    Where-Object { Test-Path -LiteralPath $_ } | Select-Object -First 1
if (-not $chrome) { throw 'Google Chrome is required for the Windows practice test.' }
Write-Output "Chrome $((Get-Item -LiteralPath $chrome).VersionInfo.ProductVersion)"
if (-not (Get-ApertureWebViewVersion)) {
    if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted') {
        throw 'Install the Microsoft Edge WebView2 Evergreen Runtime first.'
    }
    $file = Join-Path $env:RUNNER_TEMP 'MicrosoftEdgeWebView2Setup.exe'
    Invoke-WebRequest 'https://go.microsoft.com/fwlink/p/?LinkId=2124703' -OutFile $file
    $signature = Get-AuthenticodeSignature -FilePath $file
    if ($signature.Status -ne 'Valid' -or $signature.SignerCertificate.Subject -notmatch 'CN=Microsoft Corporation(,|$)') {
        throw 'WebView2 bootstrapper publisher could not be verified.'
    }
    $process = Start-Process -FilePath $file -ArgumentList '/silent','/install' -Wait -PassThru
    if ($process.ExitCode -ne 0 -or -not (Get-ApertureWebViewVersion)) {
        throw "WebView2 setup failed ($($process.ExitCode))."
    }
}
Write-Output "WebView2 $(Get-ApertureWebViewVersion)"
