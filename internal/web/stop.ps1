$ErrorActionPreference = 'Stop'

function Test-Independent($item, $tree) {
    $seen = @{}
    while ($item) {
        if ($item.Name -eq 'codex.exe' -and $item.CommandLine -match '--no-daemon') { return $true }
        $parent = [int]$item.ParentProcessId
        if ($seen[$parent] -or !$tree.ContainsKey($parent)) { break }
        $seen[$parent] = $true
        if ($tree[$parent].CreationDate -gt $item.CreationDate) { break }
        $item = $tree[$parent]
    }
    return $false
}

function Stop-SharedCodex([switch]$Apply) {
    $session = (Get-Process -Id $PID).SessionId
    $sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
    $tree = @{}
    Get-CimInstance Win32_Process -Filter "SessionId=$session" -Property ProcessId,ParentProcessId,CreationDate,Name,CommandLine |
        ForEach-Object { $tree[[int]$_.ProcessId] = $_ }
    $result = @{stopped=0; protected=0; failed=0; eligible=0}
    foreach ($item in $tree.Values) {
        if ($item.Name -ne 'codex.exe') { continue }
        $proc = $null
        try {
            $owner = Invoke-CimMethod -InputObject $item -MethodName GetOwnerSid
            if ($owner.ReturnValue -ne 0) { $result.failed++; continue }
            if ($owner.Sid -ne $sid) { continue }
            if (!$item.CommandLine) { $result.failed++; continue }
            if (Test-Independent $item $tree) { $result.protected++; continue }
            $proc = Get-Process -Id $item.ProcessId -ErrorAction SilentlyContinue
            if (!$proc) { continue }
            # Pin the handle and compare creation times at CIM microsecond precision.
            $null = $proc.Handle
            if ($proc.ProcessName -ne 'codex' -or [Math]::Abs($proc.StartTime.Ticks - $item.CreationDate.Ticks) -ge 10) {
                $result.failed++
                continue
            }
            $result.eligible++
            if ($Apply) {
                $proc.Kill()
                if ($proc.WaitForExit(2000)) { $result.stopped++ } else { $result.failed++ }
            }
        } catch {
            $result.failed++
        } finally {
            if ($proc) { $proc.Dispose() }
        }
    }
    $result | ConvertTo-Json -Compress
}
