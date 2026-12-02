package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// Windows PowerShell projects the inbox WinRT shell API. It exits before
// synchronisation starts; file reads and cache operations use native CFAPI.
const explorerRegistrationScript = `$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Runtime.WindowsRuntime
$manager = [Windows.Storage.Provider.StorageProviderSyncRootManager, Windows.Storage.Provider, ContentType=WindowsRuntime]
$storage = [Windows.Storage.StorageFolder, Windows.Storage, ContentType=WindowsRuntime]
$root = $env:DIKARI_STREAM_ROOT
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$id = 'Dikaricloud!' + $sid + '!' + $env:DIKARI_STREAM_HASH
if ($env:DIKARI_STREAM_ACTION -eq 'remove') {
    # Explorer can omit a temporary or offline root from its enumeration.
    # Only this user's path-derived registration ID is eligible for removal.
    try { $manager::Unregister($id) }
    catch { if ($_.Exception.GetBaseException().HResult -ne -2147023728) { throw } }
    exit 0
}
$registered = $null
try { $registered = $manager::GetSyncRootInformationForId($id) }
catch { if ($_.Exception.GetBaseException().HResult -ne -2147023728) { throw } } # ERROR_NOT_FOUND
if ($null -ne $registered) {
    if ($registered.Path.Path -ne $root) { throw 'Lokasi registrasi Dikaricloud berbeda.' }
    if (-not $registered.AllowPinning -or $registered.HydrationPolicy -ne 'Progressive') {
        $registered.HydrationPolicy = 'Progressive'
        $registered.AllowPinning = $true
        $manager::Register($registered)
    }
    exit 0
}
foreach ($item in $manager::GetCurrentSyncRoots()) {
    $other = $item.Path.Path
    if ($other -and ($other -eq $root -or $root.StartsWith(($other.TrimEnd('\') + '\'), [StringComparison]::OrdinalIgnoreCase) -or $other.StartsWith(($root.TrimEnd('\') + '\'), [StringComparison]::OrdinalIgnoreCase))) {
        throw 'Folder bertumpang tindih dengan folder penyedia cloud yang terdaftar.'
    }
}
$taskMethod = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object { $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation' + [char]96 + '1' } | Select-Object -First 1
$task = $taskMethod.MakeGenericMethod($storage).Invoke($null, @($storage::GetFolderFromPathAsync($root)))
$folder = $task.GetAwaiter().GetResult()
$info = New-Object 'Windows.Storage.Provider.StorageProviderSyncRootInfo,Windows.Storage.Provider,ContentType=WindowsRuntime'
$info.Id = $id
$info.Path = $folder
$info.DisplayNameResource = 'Dikaricloud'
$info.IconResource = "$env:SystemRoot\System32\shell32.dll,8"
$info.Version = '1'
$info.ProviderId = [Guid]'47687835-F742-45BA-86CD-606BF5F36BAC'
$info.HydrationPolicy = 'Progressive'
$info.HydrationPolicyModifier = 'AutoDehydrationAllowed'
$info.PopulationPolicy = 'AlwaysFull'
$info.InSyncPolicy = 'FileLastWriteTime'
$info.HardlinkPolicy = 'None'
$info.AllowPinning = $true
[byte[]] $identity = [Text.Encoding]::UTF8.GetBytes(("Dikaricloud:stream:v1:" + $env:DIKARI_STREAM_HASH))
$info.Context = [System.Runtime.InteropServices.WindowsRuntime.WindowsRuntimeBufferExtensions]::AsBuffer($identity)
$manager::Register($info)
`

func explorerStreamRegistration(dir, action string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToUpper(filepath.Clean(abs)))))
	exe := filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, exe, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", explorerRegistrationScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.Dir = system
	cmd.Env = append(os.Environ(), "DIKARI_STREAM_ROOT="+abs, "DIKARI_STREAM_HASH="+hash, "DIKARI_STREAM_ACTION="+action)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("registrasi Files On-Demand di Explorer: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
func ensureExplorerStreamRoot(dir string) error { return explorerStreamRegistration(dir, "register") }
func removeExplorerStreamRoot(dir string) error { return explorerStreamRegistration(dir, "remove") }
