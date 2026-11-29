#requires -Version 5.1
# All parameters are forwarded to the CLI. Configure the release source
# through SSH_LAUNCHPAD_VERSION / SSH_LAUNCHPAD_BASE_URL / SSH_LAUNCHPAD_RELEASE_DIR.
$cliArgs = @($args)
$ErrorActionPreference = 'Stop'

function Get-SLPReleaseAsset {
    param([uri]$Uri, [string]$Destination, [long]$Limit)
    Add-Type -AssemblyName System.Net.Http
    $handler = [Net.Http.HttpClientHandler]::new()
    $handler.AllowAutoRedirect = $false
    $client = [Net.Http.HttpClient]::new($handler)
    $deadline = [Threading.CancellationTokenSource]::new([TimeSpan]::FromMinutes(3))
    try {
        for ($i = 0; $i -le 10; $i++) {
            if ($Uri.Scheme -ne 'https' -or $Uri.UserInfo -or $Uri.Fragment) { throw 'Release downloads require HTTPS without URL credentials or fragment.' }
            $response = $client.GetAsync($Uri, [Net.Http.HttpCompletionOption]::ResponseHeadersRead, $deadline.Token).GetAwaiter().GetResult()
            try {
                $status = [int]$response.StatusCode
                if ($status -in @(301, 302, 303, 307, 308)) {
                    if (-not $response.Headers.Location) { throw 'Release redirect omitted its destination.' }
                    $Uri = [uri]::new($Uri, $response.Headers.Location)
                    continue
                }
                $response.EnsureSuccessStatusCode() | Out-Null
                if ($response.Content.Headers.ContentLength -gt $Limit) { throw 'Release response exceeds its size limit.' }
                $source = $response.Content.ReadAsStreamAsync().GetAwaiter().GetResult()
                try {
                    $target = [IO.File]::Open($Destination, [IO.FileMode]::CreateNew)
                    try {
                        $chunk = [byte[]]::new(65536)
                        $total = 0L
                        while (($n = $source.ReadAsync($chunk, 0, $chunk.Length, $deadline.Token).GetAwaiter().GetResult()) -gt 0) {
                            $total += $n
                            if ($total -gt $Limit) { throw 'Release response exceeds its size limit.' }
                            $target.Write($chunk, 0, $n)
                        }
                    } finally { $target.Dispose() }
                } finally { $source.Dispose() }
                return
            } finally { $response.Dispose() }
        }
        throw 'Too many redirects.'
    } finally {
        $deadline.Dispose()
        $client.Dispose()
        $handler.Dispose()
    }
}

function Expand-SLPBinary {
    param([string]$Archive, [string]$EntryName, [string]$Destination)
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = [IO.Compression.ZipFile]::OpenRead($Archive)
    try {
        $matches = @($zip.Entries | Where-Object { $_.FullName -ceq $EntryName })
        if ($matches.Count -ne 1 -or $matches[0].Length -le 0 -or $matches[0].Length -gt 268435456) {
            throw 'Expected exactly one bounded SSH Launchpad binary in the portable archive.'
        }
        # Extract exactly this entry to our filename, never using archive
        # entries as paths. Reject Unix link metadata when present.
        if ((($matches[0].ExternalAttributes -shr 16) -band 61440) -eq 40960) { throw 'Archive binary cannot be a link.' }
        $source = $matches[0].Open()
        try {
            $target = [IO.File]::Open($Destination, [IO.FileMode]::CreateNew)
            try { $source.CopyTo($target) } finally { $target.Dispose() }
        } finally { $source.Dispose() }
    } finally { $zip.Dispose() }
}

$version = if ($env:SSH_LAUNCHPAD_VERSION) { $env:SSH_LAUNCHPAD_VERSION } else { '1.0.0' }
$base = if ($env:SSH_LAUNCHPAD_BASE_URL) { $env:SSH_LAUNCHPAD_BASE_URL } else { 'https://github.com/Shallow-dusty/ssh-launchpad/releases/download' }
$stage = $null
$code = 8
try {
    if ($version -notmatch '^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$') { throw 'Invalid release version.' }
    $processor = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    $arch = switch ($processor) {
        'AMD64' { 'x64'; break }
        'ARM64' { 'ARM64'; break }
        default { throw 'Windows x64 or ARM64 is required.' }
    }
    $bundle = "SSH-Launchpad_${version}_Windows_${arch}_Portable"
    $archiveName = "$bundle.zip"
    $stage = Join-Path ([IO.Path]::GetTempPath()) ('slp-install-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $stage | Out-Null
    $manifest = Join-Path $stage 'SHA256SUMS'
    $archive = Join-Path $stage $archiveName
    if ($env:SSH_LAUNCHPAD_RELEASE_DIR) {
        Copy-Item -LiteralPath (Join-Path $env:SSH_LAUNCHPAD_RELEASE_DIR 'SHA256SUMS') -Destination $manifest
        Copy-Item -LiteralPath (Join-Path $env:SSH_LAUNCHPAD_RELEASE_DIR $archiveName) -Destination $archive
    } else {
        $release = "$($base.TrimEnd('/'))/v$version"
        Get-SLPReleaseAsset -Uri "$release/SHA256SUMS" -Destination $manifest -Limit 1048576
        Get-SLPReleaseAsset -Uri "$release/$archiveName" -Destination $archive -Limit 268435456
    }
    $entries = @(Get-Content -LiteralPath $manifest | Where-Object { $_ -cmatch ('^[0-9a-fA-F]{64}\s+\*?' + [regex]::Escape($archiveName) + '$') })
    if ($entries.Count -ne 1) { throw 'Expected one SHA-256 entry for this archive.' }
    $expected = ($entries[0] -split '\s+')[0]
    if ((Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash -ine $expected) { throw 'Release archive SHA-256 mismatch.' }

    $binary = Join-Path $stage 'ssh-launchpad.exe'
    Expand-SLPBinary -Archive $archive -EntryName "$bundle/ssh-launchpad.exe" -Destination $binary
    & $binary @cliArgs
    $code = $LASTEXITCODE
} catch {
    [Console]::Error.WriteLine($_.Exception.Message)
} finally {
    if ($stage) { Remove-Item -LiteralPath $stage -Recurse -Force -ErrorAction SilentlyContinue }
}
exit $code
