$ErrorActionPreference = 'Stop'

Describe 'Unified Windows install bootstrap' {
    BeforeAll {
        $script:Install = Join-Path (Split-Path -Parent $PSScriptRoot) 'scripts/install.ps1'
        $script:Go = (Get-Command go -ErrorAction Stop).Source
        $script:Pwsh = (Get-Command pwsh -ErrorAction Stop).Source
    }

    It 'parses on the current PowerShell without contacting a release server' {
        $tokens = $null
        $failures = $null
        [void][Management.Automation.Language.Parser]::ParseFile($script:Install, [ref]$tokens, [ref]$failures)
        $failures.Count | Should -Be 0
    }

    It 'requires verified Windows bytes and forwards unchanged CLI arguments' -Skip:(-not $IsWindows -and $PSVersionTable.PSEdition -ne 'Desktop') {
        $work = Join-Path $TestDrive 'release-fixture'
        New-Item -ItemType Directory $work | Out-Null
        $fixture = Join-Path $work 'fixture.go'
        @'
package main
import ("encoding/json";"os")
func main() {
 _ = json.NewEncoder(os.Stdout).Encode(os.Args[1:])
 os.Exit(10)
}
'@ | Set-Content -LiteralPath $fixture -Encoding utf8
        $nativeArch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
        $arch = if ($nativeArch -eq 'ARM64') { 'ARM64' } else { 'x64' }
        $bundle = "SSH-Launchpad_1.0.0_Windows_$($arch)_Portable"
        $folder = Join-Path $work $bundle
        New-Item -ItemType Directory $folder | Out-Null
        & $script:Go build -o (Join-Path $folder 'ssh-launchpad.exe') $fixture
        $LASTEXITCODE | Should -Be 0
        $archive = Join-Path $work "$bundle.zip"
        Compress-Archive -Path $folder -DestinationPath $archive
        $manifest = Join-Path $work 'SHA256SUMS'
        $digest = (Get-FileHash -Algorithm SHA256 -LiteralPath $archive).Hash
        $previous = $env:SSH_LAUNCHPAD_RELEASE_DIR
        $priorVersion = $env:SSH_LAUNCHPAD_VERSION
        try {
            $env:SSH_LAUNCHPAD_RELEASE_DIR = $work
            $env:SSH_LAUNCHPAD_VERSION = '1.0.0'
            Set-Content -LiteralPath $manifest -Value "$digest  $bundle.zip"
            $output = & $script:Pwsh -NoProfile -File $script:Install join 'example with spaces' '--json'
            $LASTEXITCODE | Should -Be 10
            $values = $output | ConvertFrom-Json
            $values[0] | Should -BeExactly 'join'
            $values[1] | Should -BeExactly 'example with spaces'
            $values[2] | Should -BeExactly '--json'
            Set-Content -LiteralPath $manifest -Value ("0" * 64 + "  $bundle.zip")
            $rejected = & $script:Pwsh -NoProfile -File $script:Install join 'not executed' 2>&1
            $LASTEXITCODE | Should -Be 8
            [string]$rejected | Should -Match 'SHA-256 mismatch'
        } finally {
            $env:SSH_LAUNCHPAD_RELEASE_DIR = $previous
            $env:SSH_LAUNCHPAD_VERSION = $priorVersion
        }
    }
}
