# PulseDash Windows collector. All settings arrive as JSON data, never commands.
# This file is sent over stdin. Keep it compatible with Windows PowerShell 5.1.
& {
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$WarningPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$cfg = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('__PROFILE__')) | ConvertFrom-Json
function Send-Packet($value) {
    [Console]::Out.WriteLine((ConvertTo-Json -InputObject $value -Compress -Depth 10))
    [Console]::Out.Flush()
}
function Test-FixedPath([string]$name) {
    if ($name -notmatch '^[a-zA-Z]:[\\/]' -or $name.Substring(2) -match '[:*?"<>|]' -or $name -match '(^|[\\/])\.\.?([\\/]|$)') { return $false }
    $drive = [IO.DriveInfo]::new($name.Substring(0,3))
    return $drive.DriveType -in @('Fixed','Removable','Ram')
}
function Test-PlainPath([string]$name) {
    if (!(Test-FixedPath $name)) { return $false }
    $part = $name.Substring(0,3)
    foreach ($piece in ($name.Substring(3) -split '[\\/]')) {
        if (!$piece) { continue }
        $part = [IO.Path]::Combine($part,$piece)
        if ([IO.File]::GetAttributes($part) -band [IO.FileAttributes]::ReparsePoint) { return $false }
    }
    return $true
}
function Get-Listing {
    $list = @{Rel=$cfg.rel;Entries=@();More=$false}
    try {
        $folder = [string]$cfg.root
        if (!$folder -or $folder -eq '/') { $folder = $env:SystemDrive + '\' }
        if ($cfg.rel -ne '.') {
            foreach ($piece in ($cfg.rel -split '/')) {
                if (!$piece -or $piece -in @('.','..') -or $piece -match '[\\:*?"<>|]') { throw 'Invalid component' }
                $folder = [IO.Path]::Combine($folder,$piece)
            }
        }
        if (!(Test-PlainPath $folder)) { throw 'Path unavailable' }
        foreach ($ent in ([IO.DirectoryInfo]::new($folder)).EnumerateFileSystemInfos()) {
            if ($list.Entries.Count -ge 256) { $list.More=$true; break }
            $isDir = [bool]($ent.Attributes -band [IO.FileAttributes]::Directory)
            $link = [bool]($ent.Attributes -band [IO.FileAttributes]::ReparsePoint)
            $bytes = 0
            if (!$isDir -and !$link) { $bytes = $ent.Length }
            $list.Entries += @{Name=$ent.Name;Directory=$isDir;Link=$link;Size=$bytes;Mode=[string]$ent.Attributes}
        }
    } catch { $list.Problem='Directory unavailable' }
    return $list
}
function Get-Links {
    foreach ($net in [Net.NetworkInformation.NetworkInterface]::GetAllNetworkInterfaces()) {
        try {
            $stats = $net.GetIPStatistics()
            $ip = $net.GetIPProperties()
            $idx = 0
            try { $idx = $ip.GetIPv4Properties().Index } catch { $idx=$ip.GetIPv6Properties().Index }
            @{Name=$net.Name;Index=$idx;Up=($net.OperationalStatus -eq 'Up');Loopback=($net.NetworkInterfaceType -eq 'Loopback')
              Primary=($ip.GatewayAddresses.Count -gt 0);RX=$stats.BytesReceived;TX=$stats.BytesSent
              InErrors=$stats.IncomingPacketsWithErrors;OutErrors=$stats.OutgoingPacketsWithErrors}
        } catch { continue }
    }
}
function Get-Extra([string]$label) {
    $info = @{OS=$label;Cores=[Environment]::ProcessorCount;Connections=-1;Processes=@();Services=@()}
    $owners = @{}
    try {
        $tasks = @(Get-CimInstance -ClassName Win32_PerfFormattedData_PerfProc_Process -OperationTimeoutSec 3 | Where-Object { $_.IDProcess -gt 0 } | Sort-Object PercentProcessorTime -Descending)
        foreach ($task in $tasks) {
            $name = [string]($task.Name -replace '#\d+$','')
            $owners[[int]$task.IDProcess]=$name
            if ($info.Processes.Count -lt 48) {
                $info.Processes += @{PID=$task.IDProcess;Name=$name;CPU=[double]$task.PercentProcessorTime;Memory=$task.WorkingSet}
            }
        }
    } catch {
        foreach ($task in (Get-Process -ErrorAction SilentlyContinue | Sort-Object WorkingSet64 -Descending | Select-Object -First 48)) {
            $info.Processes += @{PID=$task.Id;Name=$task.ProcessName;CPU=-1;Memory=$task.WorkingSet64}
        }
    }
    $units = @(Get-Service -ErrorAction SilentlyContinue)
    $wanted = $cfg.services
    if (!$wanted) { $wanted = @($units | Where-Object Status -eq 'Running' | Select-Object -First 12 -ExpandProperty Name) }
    foreach ($name in $wanted) {
        $unit = $units | Where-Object Name -eq $name | Select-Object -First 1
        $state = 'unknown'
        if ($unit) { $state = ([string]$unit.Status).ToLowerInvariant() }
        if ($state -eq 'running') { $state='active' }
        $info.Services += @{Name=$name;State=$state}
    }
    $obj = @{Info=$info}
    try {
        $properties = [Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties()
        $info.Connections = @($properties.GetActiveTcpConnections() | Where-Object State -eq 'Established').Count
        if ($cfg.checks.auto) {
            $obj.Listeners=@()
            $map = @{}
            try {
                foreach ($row in (Get-NetTCPConnection -State Listen -ErrorAction Stop)) {
                    $map[[string]$row.LocalPort] = $owners[[int]$row.OwningProcess]
                }
            } catch {}
            foreach ($ep in $properties.GetActiveTcpListeners()) {
                if ($obj.Listeners.Count -ge 256) { break }
                $bind = 'bound'
                if ($ep.Address.ToString() -in @('0.0.0.0','127.0.0.1')) { $bind='v4' }
                if ($ep.Address.ToString() -in @('::','::1')) { $bind='v6' }
                $obj.Listeners += @{Port=$ep.Port;Bind=$bind;Owner=[string]$map[[string]$ep.Port]}
            }
        }
    } catch { $obj.Listeners=@(); $obj.ListenerIssue='Listener information unavailable' }
    return $obj
}
function Get-HostSample($osInfo) {
    $load = -1
    try {
        $cpu = Get-CimInstance -ClassName Win32_PerfFormattedData_PerfOS_Processor -Filter "Name='_Total'" -OperationTimeoutSec 3
        if ($null -ne $cpu.PercentProcessorTime) { $load=[Math]::Min([double]100,[double]$cpu.PercentProcessorTime) }
    } catch {}
    $volume = [IO.DriveInfo]::new($env:SystemDrive + '\')
    return @{
        cpu_percent=$load
        memory_total_bytes=([uint64]$osInfo.TotalVisibleMemorySize * 1024)
        memory_used_bytes=([uint64]($osInfo.TotalVisibleMemorySize - $osInfo.FreePhysicalMemory) * 1024)
        disk_total_bytes=$volume.TotalSize;disk_used_bytes=($volume.TotalSize - $volume.AvailableFreeSpace)
        uptime_seconds=([long]((Get-Date) - $osInfo.LastBootUpTime).TotalSeconds)
        read_bytes_per_sec=-1;write_bytes_per_sec=-1;rx_bytes_per_sec=-1;tx_bytes_per_sec=-1
    }
}
function Get-Ping {
    $pinger=[Net.NetworkInformation.Ping]::new()
    $samples=@()
    try {
        for ($i=0;$i -lt 3;$i++) {
            $ans=$pinger.Send([string]$cfg.ping,1000)
            if ($ans.Status -eq 'Success') { $samples+=$ans.RoundtripTime }
        }
    } catch {} finally { $pinger.Dispose() }
    $rtt=''
    if ($samples.Count) { $rtt='{0:N1} ms' -f (($samples | Measure-Object -Average).Average) }
    return @{Loss=('{0:N0}%' -f (100*(3-$samples.Count)/3));RTT=$rtt}
}
function Test-Database($spec,[bool]$ipv6) {
    $clock=[Diagnostics.Stopwatch]::StartNew()
    $answer=@{Name=[string]$spec.name;Engine=[string]$spec.engine;Ready=$false}
    $ip=[Net.IPAddress]::Loopback
    if ($ipv6) { $ip=[Net.IPAddress]::IPv6Loopback }
    $client=[Net.Sockets.TcpClient]::new($ip.AddressFamily)
    try {
        if (!$client.ConnectAsync($ip,[int]$spec.port).Wait(1500)) { throw 'Timeout' }
        $stream=$client.GetStream()
        $stream.ReadTimeout=1500
        $stream.WriteTimeout=1500
        if ($spec.engine -eq 'postgres') {
            $stream.Write([byte[]](0,0,0,8,4,210,22,47),0,8)
            $answer.Ready=($stream.ReadByte() -in @(78,83))
        } elseif ($spec.engine -eq 'mysql') {
            $reader=[IO.BinaryReader]::new($stream)
            $head=$reader.ReadBytes(5)
            $answer.Ready=($head.Length -eq 5 -and $head[3] -eq 0 -and $head[4] -eq 10)
        }
    } catch {} finally { $client.Dispose() }
    $answer.Latency=$clock.Elapsed.TotalMilliseconds
    return $answer
}
function Test-Loopback {
    $port=[int]$cfg.item
    if ($cfg.kind -notin @('v4','v6') -or $port -lt 1 -or $port -gt 65535) { throw 'Invalid endpoint' }
    $v6=$cfg.kind -eq 'v6'
    if ($cfg.verb -in @('postgres','mysql')) { return Test-Database @{name='check';port=$port;engine=$cfg.verb} $v6 }
    if ($cfg.verb -notin @('http','https') -or $cfg.rel -notmatch '^/(?!/)[!-~]{0,239}$' -or $cfg.rel -match '[\\?#]') { throw 'Invalid HTTP path' }
    $ip='127.0.0.1'
    if ($v6) { $ip='[::1]' }
    $clock=[Diagnostics.Stopwatch]::StartNew()
    $request=[Net.HttpWebRequest]::Create(('{0}://{1}:{2}{3}' -f $cfg.verb,$ip,$port,$cfg.rel))
    $request.Method='GET'
    $request.Proxy=$null
    $request.AllowAutoRedirect=$false
    $request.Timeout=4000
    $response=$null
    $result=@{}
    try { $response=$request.GetResponse() } catch [Net.WebException] {
        $response=$_.Exception.Response
        if ($_.Exception.Status -eq 'TrustFailure') { $result.Problem='tls' }
    }
    if ($response) { $result.Status=[int]$response.StatusCode; $response.Close() }
    $result.Latency=$clock.Elapsed.TotalMilliseconds
    return $result
}

$pipeNames=[ordered]@{desktop='dockerDesktopLinuxEngine';'desktop-win'='dockerDesktopWindowsEngine';system='docker_engine'}
function Read-Engine([string]$pipeName) {
    $pipe=[IO.Pipes.NamedPipeClientStream]::new('.',$pipeName,[IO.Pipes.PipeDirection]::InOut,[IO.Pipes.PipeOptions]::Asynchronous,[Security.Principal.TokenImpersonationLevel]::Identification)
    try {
        $pipe.Connect(450)
        $query=[Text.Encoding]::ASCII.GetBytes("GET /containers/json?all=1 HTTP/1.0`r`nHost: docker`r`nConnection: close`r`n`r`n")
        $pipe.Write($query,0,$query.Length)
        $reader=[IO.StreamReader]::new($pipe,[Text.Encoding]::UTF8)
        $buffer=[char[]]::new(8192)
        $body=[Text.StringBuilder]::new()
        $clock=[Diagnostics.Stopwatch]::StartNew()
        do {
            $read=$reader.ReadAsync($buffer,0,$buffer.Length)
            if (!$read.Wait(2500) -or $clock.ElapsedMilliseconds -gt 3500 -or $body.Length -gt 4194304) { throw 'Docker response limit' }
            [void]$body.Append($buffer,0,$read.Result)
        } while ($read.Result -gt 0)
        $parts=$body.ToString() -split "\r\n\r\n",2
        if ($parts[0] -match '^HTTP/\S+ (401|403) ') { throw [UnauthorizedAccessException]::new() }
        if ($parts[0] -notmatch '^HTTP/\S+ 200 ' -or $parts[1] -notmatch '^\s*\[') { throw 'Invalid Docker response' }
        $parts[1] | ConvertFrom-Json
    } finally { $pipe.Dispose() }
}
function Add-DockerStats($rows,[string]$pipeName) {
    $ids=@($rows | Where-Object { $_.State -eq 'running' -and $_.ID -cmatch '^[0-9a-f]{12,64}$' } | Select-Object -First 16 | ForEach-Object { $_.ID })
    if (!$ids.Count) { return }
    $proc=$null
    try {
        $app=Get-Command docker.exe -CommandType Application -ErrorAction Stop | Select-Object -First 1
        $proc=[Diagnostics.Process]::new()
        $proc.StartInfo.FileName=$app.Source
        $proc.StartInfo.UseShellExecute=$false
        $proc.StartInfo.CreateNoWindow=$true
        $proc.StartInfo.RedirectStandardOutput=$true
        $proc.StartInfo.RedirectStandardError=$true
        $proc.StartInfo.Arguments='--host npipe:////./pipe/'+$pipeName+' stats --no-stream --format "{{.Name}} {{.CPUPerc}} {{.MemUsage}}" '+($ids -join ' ')
        [void]$proc.Start()
        $output=$proc.StandardOutput.ReadToEndAsync()
        $errText=$proc.StandardError.ReadToEndAsync()
        if (!$proc.WaitForExit(4800)) { $proc.Kill(); return }
        if ($proc.ExitCode -ne 0 -or !$output.Wait(500)) { return }
        foreach ($line in ($output.Result -split '\r?\n')) {
            if ($line -notmatch '^(\S+)\s+([\d.]+)%\s+([\d.]+)([KMGT]?)(i?)B') { continue }
            $name=$Matches[1]
            $percent=[double]$Matches[2]
            $base=1000
            if ($Matches[5]) { $base=1024 }
            $scale=0
            if ($Matches[4]) { $scale=' KMGT'.IndexOf($Matches[4].ToUpperInvariant()) }
            $bytes=[long]([double]$Matches[3] * [Math]::Pow($base,$scale))
            foreach ($item in $rows) {
                if ($item.Name -ceq $name) { $item.CPU=$percent; $item.Memory=$bytes }
            }
        }
    } catch {} finally { if ($proc) { $proc.Dispose() } }
}
function Get-Engine {
    $empty=$null
    $reason='Docker pipe missing or engine stopped'
    foreach ($tag in $pipeNames.Keys) {
        if ($cfg.checks.engine -eq 'user' -and $tag -eq 'system') { continue }
        if ($cfg.checks.engine -eq 'system' -and $tag -ne 'system') { continue }
        try { $items=@(Read-Engine $pipeNames[$tag]) }
        catch [UnauthorizedAccessException] { $reason='Docker access denied'; continue }
        catch [TimeoutException] { continue }
        catch { if ($reason -notmatch 'denied') { $reason='Docker API unavailable' }; continue }
        $list=@()
        foreach ($item in $items) {
            if (!$item.Names -or $item.Id -notmatch '^[a-f0-9]{12,64}$') { continue }
            $name=$item.Names[0].TrimStart('/')
            if ($cfg.checks.containers -and $name -notin $cfg.checks.containers) { continue }
            $health='unreported'
            if ($item.Status -match '\((unhealthy|healthy)\)') { $health=$Matches[1] }
            $ports=@($item.Ports | Where-Object PrivatePort -gt 0 | Select-Object -First 64 -Property IP,PrivatePort,PublicPort,Type)
            $image=([string]$item.Image -split '/')[-1] -split '[:@]'
            if ($image[0] -notin @("postgres","postgresql","mysql","mariadb","timescaledb","nginx","caddy","httpd","traefik","apache","tomcat")) { $image[0]="" }
            $list+=@{ID=[string]$item.Id;Name=$name;State=$item.State;Health=$health;Service=$image[0];Ports=$ports;CPU=-1;Memory=0}
            if ($list.Count -ge 256) { break }
        }
        $engine=@{DockerChecked=$true;DockerEngine=$tag;Containers=$list}
        if ($list.Count) { Add-DockerStats $list $pipeNames[$tag]; return $engine }
        if ($null -eq $empty) { $empty=$engine }
    }
    if ($empty) { return $empty }
    return @{DockerChecked=$true;DockerError=$reason}
}
$offsets=@{}
function Get-LogUpdates {
    $out=[Collections.ArrayList]::new()
    foreach ($spec in $cfg.checks.logs) {
        $fileName=[string]$spec.path
        $stream=$null
        try {
            if (!(Test-PlainPath $fileName)) { throw 'Unavailable' }
            $stream=[IO.File]::Open($fileName,[IO.FileMode]::Open,[IO.FileAccess]::Read,([IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete))
            $length=$stream.Length
            if (!$offsets.ContainsKey($fileName) -or $offsets[$fileName] -lt 0 -or ($length - $offsets[$fileName]) -gt 16384) { $offsets[$fileName]=$length }
            if ($offsets[$fileName] -gt $length) { $offsets[$fileName]=0 }
            $stream.Position=$offsets[$fileName]
            $buf=[byte[]]::new(16384)
            $n=$stream.Read($buf,0,$buf.Length)
            $begin=0
            for ($i=0;$i -lt $n;$i++) {
                if ($buf[$i] -ne 10) { continue }
                if ($i-$begin -le 2048 -and $out.Count -lt 48) {
                    $line=[Text.Encoding]::UTF8.GetString($buf,$begin,$i-$begin).TrimEnd([char]13)
                    [void]$out.Add(@($spec.name,$line))
                }
                $begin=$i+1
            }
            $offsets[$fileName]+=$begin
        } catch {
            if (!$offsets.ContainsKey($fileName) -or $offsets[$fileName] -ne -1) { [void]$out.Add(@($spec.name,'Warning: log file unavailable')) }
            $offsets[$fileName]=-1
        } finally { if ($stream) { $stream.Dispose() } }
    }
    return ,$out.ToArray()
}
function Invoke-ConfirmedAction {
    $target=[string]$cfg.item
    $verb=[string]$cfg.verb
    if ($verb -notin @('start','stop','restart')) { throw 'Unsupported operation' }
    if ($cfg.kind -eq 'docker' -and $target -cmatch '^[a-f0-9]{12,64}$') {
        $pipe=$pipeNames[[string]$cfg.checks.active_engine]
        if (!$pipe) { throw 'Unknown engine' }
        $cli=Get-Command docker.exe -CommandType Application -ErrorAction Stop | Select-Object -First 1
        & $cli.Source --host ('npipe:////./pipe/'+$pipe) $verb $target | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Docker action failed' }
    } elseif ($cfg.kind -eq 'service' -and $target -cin $cfg.services -and $target -cmatch '^[a-zA-Z0-9][a-zA-Z0-9@_.-]*$') {
        switch ($verb) {
            'start' { Start-Service -Name $target -ErrorAction Stop }
            'stop' { Stop-Service -Name $target -ErrorAction Stop }
            'restart' { Restart-Service -Name $target -ErrorAction Stop }
        }
    } else { throw 'Unsupported action' }
    [Console]::Out.WriteLine('ok')
}
switch ($cfg.mode) {
    'files' { Send-Packet (Get-Listing); return }
    'check' { Send-Packet (Test-Loopback); return }
    'extra' { Send-Packet (Get-Extra 'Windows'); return }
    'ping' { Send-Packet (Get-Ping); return }
    'action' { Invoke-ConfirmedAction; return }
    'sample' {}
    default { throw 'Unknown monitoring mode' }
}
$first=$true
$initial=@(Get-Links)
$timer=[Diagnostics.Stopwatch]::StartNew()
$nextExtras=0
$nextDocker=0
$nextDB=0
$nextPing=0
do {
    $now=$timer.Elapsed.TotalSeconds
    $osInfo=Get-CimInstance -ClassName Win32_OperatingSystem -OperationTimeoutSec 4
    if ($first -or $now -ge $nextExtras) {
        $extra=Get-Extra ([string]$osInfo.Caption)
        $nextExtras=$now+8
    }
    $packet=@{Platform='windows';SystemDrive=$env:SystemDrive;Host=(Get-HostSample $osInfo);Info=$extra.Info;Logs=(Get-LogUpdates)}
    if ($cfg.checks.auto) { $packet.Listeners=$extra.Listeners; $packet.ListenerIssue=$extra.ListenerIssue }
    if ($first) {
        $packet.Dir=Get-Listing
        $packet.Baseline=$initial
        if ($timer.ElapsedMilliseconds -lt 300) { Start-Sleep -Milliseconds 300 }
        $packet.Elapsed=$timer.Elapsed.TotalSeconds
        $first=$false
    }
    $packet.Links=@(Get-Links)
    if ($cfg.checks.docker -and $now -ge $nextDocker) {
        $engine=Get-Engine
        foreach ($field in $engine.Keys) { $packet[$field]=$engine[$field] }
        $nextDocker=$now+8
    }
    if ($cfg.checks.databases -and $now -ge $nextDB) {
        $packet.DB=@(foreach ($spec in $cfg.checks.databases) { Test-Database $spec $false })
        $nextDB=$now+30
    }
    if ($cfg.ping -and $now -ge $nextPing) { $packet.Ping=Get-Ping; $nextPing=$now+20 }
    Send-Packet $packet
    if (!$cfg.once) { Start-Sleep -Milliseconds 1800 }
} while (!$cfg.once)
}
