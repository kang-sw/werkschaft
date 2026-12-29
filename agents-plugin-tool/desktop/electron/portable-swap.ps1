# Applies one prepared portable update, or puts the previous version back.
# Windows PowerShell 5.1. A copy named swap.ps1 runs from the update's own work
# directory, which it finds through WERKSCHAFT_PORTABLE_WORK, so no path is ever
# part of a command line. Paths go only to literal [IO.*] calls: cmdlets would
# read [ ] as wildcards.
#
#   Bootstrap  starts Apply in a process that outlives the app
#   Apply      reports ready, waits for commit.json, then swaps the owned files
#   Recover    undoes journal.jsonl; recover.cmd runs it, as often as needed
param([string]$Mode = 'Apply')
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

# A cold module cache can make discovery outlast the bootstrap deadline.
# Load only the inbox commands, without changing the relaunched app's environment.
$PSModuleAutoLoadingPreference = 'None'
Import-Module "$PSHOME\Modules\Microsoft.PowerShell.Utility\Microsoft.PowerShell.Utility.psd1" -ErrorAction Stop
Import-Module "$PSHOME\Modules\Microsoft.PowerShell.Management\Microsoft.PowerShell.Management.psd1" -ErrorAction Stop

$invariant = [Globalization.CultureInfo]::InvariantCulture
$utf8 = [Text.UTF8Encoding]::new($false)
$slash = [char]'/'
$fields = 'nonce', 'target', 'outgoing', 'incoming', 'work', 'pid', 'created'

function Read-Json([string]$path) { ConvertFrom-Json ([IO.File]::ReadAllText($path)) }

# Appears complete or not at all, and never replaces an existing file.
function Publish-Json([string]$path, $value) {
  $bytes = $utf8.GetBytes((ConvertTo-Json $value -Compress -Depth 4))
  $temp = $path + '.' + $PID + '.tmp'
  $stream = [IO.File]::Open($temp, 'Create', 'Write', 'None')
  try { $stream.Write($bytes, 0, $bytes.Length); $stream.Flush($true) } finally { $stream.Dispose() }
  try { [IO.File]::Move($temp, $path) } catch { [IO.File]::Delete($temp); throw }
}

function Get-Created($process) { $process.StartTime.ToFileTimeUtc().ToString($invariant) }

$plan = Read-Json ([IO.Path]::Combine($env:WERKSCHAFT_PORTABLE_WORK, 'plan.json'))
$work = [string]$plan.work
$target = [string]$plan.target
if ($plan.version -ne 1 -or [IO.Path]::GetFileName($work) -cne ('.Werkschaft.update-' + $plan.nonce) -or
    [IO.Path]::GetDirectoryName($work) -ne [IO.Path]::GetDirectoryName($target)) { throw 'Unknown update plan' }
$staged = [IO.Path]::Combine($work, 'unpacked\Werkschaft')
$backup = [IO.Path]::Combine($work, 'previous')
$identityFile = [IO.Path]::Combine($work, 'helper.json')
$readyFile = [IO.Path]::Combine($work, 'ready.json')
$cancelFile = [IO.Path]::Combine($work, 'cancel.json')
$commitFile = [IO.Path]::Combine($work, 'commit.json')
$journalFile = [IO.Path]::Combine($work, 'journal.jsonl')
$launchedFile = [IO.Path]::Combine($plan.records, 'launched.json')
$failureFile = [IO.Path]::Combine($plan.records, 'failure.json')
$logFile = [IO.Path]::Combine($plan.records, 'helper.log')

# The bootstrap and the helper both record the helper's identity; the first wins.
function Publish-Identity([int]$id, [string]$created) {
  if ([IO.File]::Exists($identityFile)) { return }
  try { Publish-Json $identityFile ([ordered]@{ nonce = $plan.nonce; pid = $id; created = $created }) } catch {
    if (-not [IO.File]::Exists($identityFile)) { throw }
  }
}

if ($Mode -eq 'Bootstrap') {
  $arguments = '-NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -WindowStyle Hidden -Command "' +
    '& ([ScriptBlock]::Create([IO.File]::ReadAllText([IO.Path]::Combine($env:WERKSCHAFT_PORTABLE_WORK, ''swap.ps1'')))) -Mode Apply"'
  $powershell = [IO.Path]::Combine([Environment]::SystemDirectory, 'WindowsPowerShell\v1.0\powershell.exe')
  try { $child = Start-Process -FilePath $powershell -ArgumentList $arguments -WindowStyle Hidden -PassThru } catch {
    [Console]::Error.WriteLine($_.Exception.Message)
    exit 3 # tells the app that no helper exists
  }
  Publish-Identity $child.Id (Get-Created $child)
  exit 0
}

# --- log and records ---

$log = @{ open = $false; lines = 0 }
function Write-Log([string]$text) {
  if (-not $log.open -or $log.lines -ge 200) { return }
  $log.lines++
  if ($text.Length -gt 2000) { $text = $text.Substring(0, 2000) }
  try { [IO.File]::AppendAllText($logFile, [DateTime]::UtcNow.ToString('s', $invariant) + 'Z ' + $text + "`r`n", $utf8) } catch { }
}

function Get-Reason($record) { $record.Exception.GetBaseException().Message }
function Get-Code($record) { $record.Exception.GetBaseException().HResult -band 0xFFFF }

function New-Record([hashtable]$extra = @{}) {
  $record = [ordered]@{}
  foreach ($name in $fields) { $record[$name] = $binding.$name }
  foreach ($name in $extra.Keys) { $record[$name] = $extra[$name] }
  $record
}

# --- paths ---

function Get-Full([string]$root, [string]$relative) { [IO.Path]::Combine($root, $relative.Replace('/', '\')) }

# Refuses a path that passes through a link. A cloud placeholder also carries
# the reparse attribute but has no LinkType.
function Assert-Plain([string]$root, [string]$relative) {
  $path = $root
  foreach ($part in @('') + $relative.Split($slash)) {
    if ($part) { $path = [IO.Path]::Combine($path, $part) }
    try { $attributes = [IO.File]::GetAttributes($path) } catch [IO.FileNotFoundException], [IO.DirectoryNotFoundException] { return }
    if (($attributes -band [IO.FileAttributes]::ReparsePoint) -and (Get-Item -LiteralPath $path -Force).LinkType) {
      throw "Not moving through a link: $path"
    }
  }
}

function New-NameSet { , [Collections.Generic.HashSet[string]]::new([StringComparer]::OrdinalIgnoreCase) }

function Get-Parents($files) {
  $set = New-NameSet
  foreach ($file in $files) {
    $at = $file.LastIndexOf($slash)
    while ($at -gt 0 -and $set.Add($file.Substring(0, $at))) { $at = $file.LastIndexOf($slash, $at - 1) }
  }
  , $set
}

# --- processes that hold owned files ---

$holderSource = @'
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;
public static class WerkschaftHolders {
  [StructLayout(LayoutKind.Sequential)]
  public struct UniqueProcess { public int Id; public System.Runtime.InteropServices.ComTypes.FILETIME Start; }
  [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
  public struct ProcessInfo {
    public UniqueProcess Process;
    [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 256)] public string AppName;
    [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 64)] public string ServiceName;
    public int Type; public uint Status; public uint Session;
    [MarshalAs(UnmanagedType.Bool)] public bool Restartable;
  }
  [DllImport("rstrtmgr.dll", CharSet = CharSet.Unicode)]
  static extern int RmStartSession(out uint session, int flags, StringBuilder key);
  [DllImport("rstrtmgr.dll", CharSet = CharSet.Unicode)]
  static extern int RmRegisterResources(uint session, uint fileCount, string[] files, uint processCount, IntPtr processes, uint serviceCount, string[] services);
  [DllImport("rstrtmgr.dll", CharSet = CharSet.Unicode)]
  static extern int RmGetList(uint session, out uint needed, ref uint count, [In, Out] ProcessInfo[] processes, ref uint reasons);
  [DllImport("rstrtmgr.dll")]
  static extern int RmEndSession(uint session);
  static void Check(int error) { if (error != 0) throw new InvalidOperationException("Restart Manager error " + error); }
  public static int[] Find(string[] files) {
    uint session;
    Check(RmStartSession(out session, 0, new StringBuilder(33)));
    try {
      Check(RmRegisterResources(session, (uint)files.Length, files, 0, IntPtr.Zero, 0, null));
      ProcessInfo[] list = new ProcessInfo[16];
      for (int attempt = 0; ; attempt++) {
        uint needed, count = (uint)list.Length, reasons = 0;
        int error = RmGetList(session, out needed, ref count, list, ref reasons);
        if (error == 234 && attempt < 8) { list = new ProcessInfo[needed + 16]; continue; }
        Check(error);
        List<int> ids = new List<int>();
        for (int i = 0; i < count; i++) ids.Add(list[i].Process.Id);
        return ids.ToArray();
      }
    } finally { RmEndSession(session); }
  }
}
'@

# Asks Windows instead of opening the files, which could make the running app
# fail to open one of them at that moment.
function Get-Holders([string[]]$files) {
  try {
    if (-not ('WerkschaftHolders' -as [type])) { Add-Type -TypeDefinition $holderSource -IgnoreWarnings }
    $ids = [WerkschaftHolders]::Find($files)
  } catch {
    Write-Log ('Restart Manager is unavailable: ' + (Get-Reason $_))
    # Without it, still find programs started from an owned file.
    $owned = New-NameSet
    foreach ($file in $files) { $null = $owned.Add($file) }
    $ids = foreach ($process in [Diagnostics.Process]::GetProcesses()) {
      try { if ($owned.Contains($process.MainModule.FileName)) { $process.Id } } catch { }
    }
  }
  foreach ($id in $ids) {
    try { $name = [Diagnostics.Process]::GetProcessById($id).ProcessName } catch { continue } # it has ended
    [ordered]@{ pid = $id; name = $name }
  }
}

# Electron's crashpad child is absent from app.getAppMetrics(). Only PRECOMMIT
# may disregard it; after commit its files must unlock like every other holder.
function Test-ExpectedCrashpad([int]$id, [string]$exe, [hashtable]$inspected) {
  if (-not $inspected.ContainsKey($id)) {
    $entry = @{ process = $null; expected = $false }
    $inspected[$id] = $entry
    try {
      # Retain the handle with the cached answer so Windows cannot reuse the id.
      $entry.process = [Diagnostics.Process]::GetProcessById($id)
      $null = $entry.process.Handle
      if (-not (Get-Module -Name CimCmdlets)) {
        Import-Module "$PSHOME\Modules\CimCmdlets\CimCmdlets.psd1" -ErrorAction Stop
      }
      $info = Get-CimInstance Win32_Process -Filter "ProcessId = $id" -Property ParentProcessId, ExecutablePath, CommandLine
      if ($null -ne $info -and $info.ParentProcessId -eq $plan.parent -and
          [StringComparer]::OrdinalIgnoreCase.Equals([string]$info.ExecutablePath, $exe)) {
        $image = '(?i:' + [regex]::Escape($exe) + ')'
        $pattern = '\A(?:"' + $image + '"|' + $image + ')[ \t]+(?:"--type=crashpad-handler"|--type=crashpad-handler)(?:[ \t]|\z)'
        $entry.expected = [regex]::IsMatch([string]$info.CommandLine, $pattern)
      }
    } catch { } # Unknown identity stays blocked. Never log command lines.
  }
  $inspected[$id].expected
}

# Opening for exclusive write fails for every open handle and running program.
function Test-Locked([string]$file) {
  if (-not [IO.File]::Exists($file)) { return $false }
  $access = 'ReadWrite'
  if ([IO.File]::GetAttributes($file) -band [IO.FileAttributes]::ReadOnly) { $access = 'Read' }
  try { [IO.File]::Open($file, 'Open', $access, 'None').Dispose(); return $false } catch {
    return (Get-Code $_) -in 32, 33, 1224
  }
}

function Wait-Unlocked([string[]]$files, [int]$seconds) {
  $deadline = [DateTime]::UtcNow.AddSeconds($seconds)
  $locked = $files
  while ($true) {
    $locked = @($locked | Where-Object { Test-Locked $_ })
    if (-not $locked.Count) { return }
    if ([DateTime]::UtcNow -ge $deadline) {
      $names = @(Get-Holders $locked | Select-Object -First 10 | ForEach-Object { $_.name + ' (process ' + $_.pid + ')' }) -join ', '
      throw ('In use by ' + $(if ($names) { $names } else { 'another program' }) + ': ' + $locked[0])
    }
    Start-Sleep -Milliseconds 250
  }
}

# --- journaled moves ---

# One line reaches the disk before the change it names. A line without its line
# feed was cut off, so its change never began.
function Add-Journal($entry) {
  $bytes = $utf8.GetBytes((ConvertTo-Json $entry -Compress) + "`n")
  $journal.Write($bytes, 0, $bytes.Length)
  $journal.Flush($true)
}

function Read-Journal {
  $journal.Position = 0
  $text = [IO.StreamReader]::new($journal, $utf8).ReadToEnd()
  $end = $text.LastIndexOf([char]10)
  if ($end -lt 0) { return }
  $names = New-NameSet
  foreach ($name in @($plan.oldFiles) + @($plan.newFiles)) { $null = $names.Add($name) }
  $parents = Get-Parents $plan.newFiles
  foreach ($line in $text.Substring(0, $end).Split([char]10)) {
    $entry = ConvertFrom-Json $line
    $known = if ($entry.op -ceq 'mkdir') { $parents.Contains($entry.path) } else { $entry.op -cin 'out', 'in' -and $names.Contains($entry.path) }
    if (-not $known) { throw 'Unknown journal entry' }
    $entry
  }
}

# Security software may hold a file briefly. File.Move never replaces a file.
function Move-Plain([string]$fromRoot, [string]$toRoot, [string]$relative) {
  $from = Get-Full $fromRoot $relative
  $to = Get-Full $toRoot $relative
  $deadline = [DateTime]::UtcNow.AddSeconds(10)
  while ($true) {
    Assert-Plain $fromRoot $relative
    Assert-Plain $toRoot $relative
    try { [IO.File]::Move($from, $to); return } catch {
      if ((Get-Code $_) -notin 5, 32, 33 -or [DateTime]::UtcNow -ge $deadline) { throw }
    }
    Start-Sleep -Milliseconds 250
  }
}

function Add-Parents([string]$root, [string]$relative, [bool]$record) {
  Assert-Plain $root $relative
  $null = [IO.Directory]::CreateDirectory($root)
  $parts = $relative.Split($slash)
  for ($i = 0; $i -lt $parts.Length - 1; $i++) {
    $name = $parts[0..$i] -join '/'
    $path = Get-Full $root $name
    if ([IO.Directory]::Exists($path)) { continue }
    if ($record) { Add-Journal ([ordered]@{ op = 'mkdir'; path = $name }) }
    $null = [IO.Directory]::CreateDirectory($path)
  }
}

function Move-Owned([string]$op, [string]$relative) {
  if ($op -ceq 'out') { $fromRoot = $target; $toRoot = $backup } else { $fromRoot = $staged; $toRoot = $target }
  Add-Parents $toRoot $relative ($op -ceq 'in')
  $info = [IO.FileInfo]::new((Get-Full $fromRoot $relative))
  # A missing file reads as size null, which undo could never verify.
  if (-not $info.Exists) { throw ('The file to move is missing: ' + $info.FullName) }
  Add-Journal ([ordered]@{ op = $op; path = $relative; size = $info.Length; time = $info.LastWriteTimeUtc.Ticks.ToString($invariant) })
  Move-Plain $fromRoot $toRoot $relative
}

# Only directories that held owned files and that the new version does not use;
# deleting without recursion keeps any that still hold something.
function Remove-EmptyParents {
  $keep = Get-Parents $plan.newFiles
  $old = Get-Parents $plan.oldFiles
  foreach ($name in ($old | Sort-Object -Property Length -Descending)) {
    if ($keep.Contains($name)) { continue }
    try { Assert-Plain $target $name; [IO.Directory]::Delete((Get-Full $target $name)) } catch { }
  }
}

# --- undo: decided from what is on disk, so it can stop and run again ---

function Test-Same([string]$path, $entry) {
  $info = [IO.FileInfo]::new($path)
  $info.Exists -and $info.Length -eq $entry.size -and $info.LastWriteTimeUtc.Ticks.ToString($invariant) -ceq $entry.time
}

function Undo-Entry($entry) {
  $live = Get-Full $target $entry.path
  if ($entry.op -ceq 'mkdir') {
    try { Assert-Plain $target $entry.path; [IO.Directory]::Delete($live) } catch { } # absent, or holds user files
  } elseif ($entry.op -ceq 'in') {
    if ([IO.File]::Exists((Get-Full $staged $entry.path))) { return } # not moved, or already back
    if (-not (Test-Same $live $entry)) { throw 'the installed file is missing or was changed' }
    Add-Parents $staged $entry.path $false
    Move-Plain $target $staged $entry.path
  } else {
    if (-not [IO.File]::Exists((Get-Full $backup $entry.path))) {
      if (Test-Same $live $entry) { return } # not moved, or already back
      throw 'the previous file is missing'
    }
    Add-Parents $target $entry.path $false
    Move-Plain $backup $target $entry.path
  }
}

# Restores as much as possible and returns what it could not.
function Undo-Journal($entries) {
  $problems = [Collections.Generic.List[string]]::new()
  for ($i = $entries.Count - 1; $i -ge 0; $i--) {
    try { Undo-Entry $entries[$i] } catch { $problems.Add($entries[$i].path + ': ' + (Get-Reason $_)) }
  }
  , $problems
}

# What Undo-Journal would fail on, found before it changes anything.
function Find-Conflicts($entries) {
  $leaving = New-NameSet
  foreach ($entry in $entries) {
    if ($entry.op -cne 'in' -or [IO.File]::Exists((Get-Full $staged $entry.path))) { continue }
    if (Test-Same (Get-Full $target $entry.path) $entry) { $null = $leaving.Add($entry.path) }
    else { $entry.path + ': the installed file is missing or was changed' }
  }
  foreach ($entry in $entries) {
    if ($entry.op -cne 'out') { continue }
    $live = Get-Full $target $entry.path
    if (-not [IO.File]::Exists((Get-Full $backup $entry.path))) {
      if (-not (Test-Same $live $entry)) { $entry.path + ': the previous file is missing' }
    } elseif ([IO.File]::Exists($live) -and -not $leaving.Contains($entry.path)) {
      $entry.path + ': another file is in its place'
    }
  }
}

$oldPaths = @(foreach ($file in $plan.oldFiles) { Get-Full $target $file })
$newPaths = @(foreach ($file in $plan.newFiles) { Get-Full $target $file })

# --- Recover ---

if ($Mode -eq 'Recover') {
  $log.open = $true
  try {
    if (-not [IO.File]::Exists($journalFile)) {
      Write-Output 'This update did not change any files. There is nothing to put back.'
      exit 0
    }
    if ([IO.File]::Exists([IO.Path]::Combine($plan.records, 'healthy.json'))) {
      throw 'The new version started normally, so its backup may already be gone.'
    }
    $binding = Read-Json ([IO.Path]::Combine($work, 'attempt.json'))
    try { $journal = [IO.File]::Open($journalFile, 'Open', 'ReadWrite', 'Read') } catch {
      throw 'The update is still running. Wait for it to finish, then try again.'
    }
    Write-Output 'Putting the previous version back...'
    Wait-Unlocked ($oldPaths + $newPaths) $plan.lockSeconds
    $entries = @(Read-Journal)
    $problems = @(Find-Conflicts $entries)
    if ($problems.Count) { throw ('Nothing was changed. ' + (($problems | Select-Object -First 20) -join "`r`n")) }
    $problems = Undo-Journal $entries
    if ($problems.Count) { throw ('Some files could not be put back. ' + (($problems | Select-Object -First 20) -join "`r`n")) }
    if (-not [IO.File]::Exists($failureFile)) { Publish-Json $failureFile (New-Record @{ reason = 'failed' }) }
    [IO.File]::Delete($launchedFile)
    Write-Log 'Recovery put the previous version back.'
    Write-Output 'The previous version is back. You can start Werkschaft.'
    exit 0
  } catch {
    Write-Log ('Recovery stopped: ' + (Get-Reason $_))
    Write-Output (Get-Reason $_)
    Write-Output 'Close Werkschaft and every program that uses its folder, then try again.'
    exit 1
  }
}

# --- Apply: until commit.json appears, nothing in the install may change ---

$created = Get-Created ([Diagnostics.Process]::GetCurrentProcess())
$binding = [ordered]@{ nonce = $plan.nonce; target = $target; outgoing = $plan.outgoing; incoming = $plan.incoming
  work = $work; pid = $PID; created = $created }
Publish-Identity $PID $created
if ([IO.File]::Exists($cancelFile)) { exit 0 }

try {
  # The open handle keeps this process id from being reused. Only a live app can
  # commit, so if the id already belonged to something else no commit follows.
  $parent = [Diagnostics.Process]::GetProcessById([int]$plan.parent)
  $null = $parent.Handle
  $ignored = @($plan.ignore) + @([int]$plan.parent, $PID)
  $inspected = @{}
  $exe = [IO.Path]::GetFullPath((Get-Full $target $plan.exe))
  $deadline = [DateTime]::UtcNow.AddSeconds($plan.lockSeconds)
  while ($true) {
    if ([IO.File]::Exists($cancelFile)) { exit 0 }
    $holders = @(Get-Holders $oldPaths | Where-Object {
      $ignored -notcontains $_.pid -and -not (Test-ExpectedCrashpad $_.pid $exe $inspected)
    })
    if (-not $holders.Count -or [DateTime]::UtcNow -ge $deadline) { break }
    Start-Sleep -Milliseconds 500
  }
  $deadline = [DateTime]::UtcNow.AddSeconds($plan.waitSeconds)
  Publish-Json $readyFile (New-Record @{ holders = @($holders | Select-Object -First 20); problem = $null })
} catch {
  $reason = Get-Reason $_
  try { Publish-Json $readyFile (New-Record @{ holders = @(); problem = $reason }) } catch { }
  exit 1
}

while ($true) {
  # Sampled first: the app commits and then exits at once.
  $ended = $parent.HasExited -or [DateTime]::UtcNow -ge $deadline
  if ([IO.File]::Exists($cancelFile)) { exit 0 }
  if ([IO.File]::Exists($commitFile)) { break }
  if ($ended) { exit 0 }
  Start-Sleep -Milliseconds 100
}

# --- committed: the app is quitting, so every outcome must be recorded ---

function Start-App([bool]$updated) {
  # Set here rather than through ProcessStartInfo, which rejects an environment
  # holding two names that differ only by case. Setting '' removes a name.
  [Environment]::SetEnvironmentVariable('WERKSCHAFT_PORTABLE_BOOT_NONCE', $(if ($updated) { $plan.nonce } else { '' }))
  [Environment]::SetEnvironmentVariable('WERKSCHAFT_PORTABLE_WORK', '')
  [Environment]::SetEnvironmentVariable('PSExecutionPolicyPreference', '')
  $start = [Diagnostics.ProcessStartInfo]::new((Get-Full $target $plan.exe), [string]$plan.arguments)
  $start.WorkingDirectory = $target
  $start.UseShellExecute = $false
  $child = [Diagnostics.Process]::Start($start)
  # Only decides whether to roll back now. It never permits deleting the backup.
  if ($updated -and $child.WaitForExit(2000) -and $child.ExitCode -ne 0) { throw "The new version exited with code $($child.ExitCode)" }
}

$journal = $null
$failed = $false
try {
  # Without these lines on disk, a stopped swap could not be repaired by hand.
  [IO.File]::AppendAllText($logFile, (@(
    'If Werkschaft does not start after this update, close it and open this file to put the previous version back:'
    '  ' + [IO.Path]::Combine($work, 'recover.cmd')
    'It can be run again if it is interrupted, and it never replaces files it does not recognize.'
    'Until Werkschaft starts normally, keep this folder; it holds the previous version:'
    '  ' + $work
    '') -join "`r`n"), $utf8)
  $log.open = $true
  Write-Log "Updating $target from $($plan.outgoing) to $($plan.incoming)"
  $commit = Read-Json $commitFile
  foreach ($name in $fields) { if ([string]$commit.$name -cne [string]$binding.$name) { throw 'The commit names another update' } }
  if (-not $parent.WaitForExit([int]$plan.waitSeconds * 1000)) { throw 'Werkschaft did not exit' }
  Wait-Unlocked $oldPaths $plan.waitSeconds
  # Held for writing until this process ends, so Recover cannot run beside it.
  $journal = [IO.File]::Open($journalFile, 'CreateNew', 'ReadWrite', 'Read')
  foreach ($file in $plan.oldFiles) { Move-Owned 'out' $file }
  Remove-EmptyParents
  foreach ($file in $plan.newFiles) { Move-Owned 'in' $file }
  Start-App $true
} catch {
  $failed = $true
  Write-Log ('Update failed: ' + (Get-Reason $_))
}

if (-not $failed) {
  try { Publish-Json $launchedFile (New-Record) } catch { Write-Log ('Could not record the launch: ' + (Get-Reason $_)) }
  Write-Log "Started $($plan.incoming). The previous version stays in $backup until the new one has started normally."
  exit 0
}

try {
  if ($journal) {
    # Processes of a new version that exited at once may still be closing.
    try { Wait-Unlocked $newPaths $plan.waitSeconds } catch { Write-Log (Get-Reason $_) }
    $problems = Undo-Journal @(Read-Journal)
    foreach ($problem in $problems) { Write-Log ('Not restored: ' + $problem) }
    # Without failure.json the attempt stays visible as interrupted.
    if ($problems.Count) { throw 'The previous version was not fully restored. Follow the steps at the top of this file.' }
  }
  Write-Log "The previous version $($plan.outgoing) is in place."
  Publish-Json $failureFile (New-Record @{ reason = 'failed' })
  if ($parent.HasExited) { Start-App $false }
} catch { Write-Log (Get-Reason $_) }
exit 1
