<#
.SYNOPSIS
  Install the toolkit on Windows from PowerShell: find Git Bash and run
  scripts/install.sh with it.

.DESCRIPTION
  Claude Code on Windows runs the plugin's hooks with Git Bash, so the toolkit
  needs Git for Windows; this script is only a way in from PowerShell. It
  finds bash.exe ($env:CLAUDE_CODE_GIT_BASH_PATH, the Git for Windows next to
  git.exe on PATH, then the usual install folders; never the WSL bash.exe in
  System32), stops when the checkout has CRLF line endings that bash cannot
  run, warns when jq is not on Git Bash's PATH, and passes its arguments to
  install.sh. Exit status: install.sh's, or 1 when Git Bash is missing or the
  checkout has CRLF line endings.

.EXAMPLE
  powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\install.ps1
  powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\install.ps1 --check
#>
$ErrorActionPreference = 'Stop'

function Find-GitBash {
  if ($env:CLAUDE_CODE_GIT_BASH_PATH -and (Test-Path -LiteralPath $env:CLAUDE_CODE_GIT_BASH_PATH -PathType Leaf)) {
    return $env:CLAUDE_CODE_GIT_BASH_PATH
  }
  $candidates = @()
  $git = Get-Command git.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
  if ($git) {
    # git.exe lives in <Git>\cmd, <Git>\bin or <Git>\mingw64\bin.
    $dir = Split-Path -Parent $git.Source
    $candidates += (Join-Path (Split-Path -Parent $dir) 'bin\bash.exe')
    $candidates += (Join-Path (Split-Path -Parent (Split-Path -Parent $dir)) 'bin\bash.exe')
  }
  foreach ($base in @($env:ProgramFiles, ${env:ProgramFiles(x86)}, (Join-Path "$env:LOCALAPPDATA" 'Programs'))) {
    if ($base) { $candidates += (Join-Path $base 'Git\bin\bash.exe') }
  }
  foreach ($c in $candidates) {
    if (Test-Path -LiteralPath $c -PathType Leaf) { return $c }
  }
  return $null
}

$bash = Find-GitBash
if (-not $bash) {
  [Console]::Error.WriteLine('install.ps1: Git Bash not found. Install Git for Windows (winget install Git.Git), or set CLAUDE_CODE_GIT_BASH_PATH to its bin\bash.exe, then re-run.')
  exit 1
}

$installSh = Join-Path $PSScriptRoot 'install.sh'
if ([IO.File]::ReadAllText($installSh).Contains("`r`n")) {
  [Console]::Error.WriteLine("install.ps1: $installSh has CRLF line endings, which bash cannot run (git checked it out with core.autocrlf=true before .gitattributes was in place). Clone the repository again, then re-run.")
  exit 1
}

& $bash -c 'command -v jq >/dev/null'
if ($LASTEXITCODE -ne 0) {
  Write-Warning 'jq is not on Git Bash''s PATH; the hooks need it. Install it (winget install jqlang.jq) and open a new terminal.'
}

& $bash ($installSh -replace '\\', '/') @args
exit $LASTEXITCODE
