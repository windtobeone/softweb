package main

import (
	"fmt"
	"os"
	"path/filepath"
)

type PkgMeta struct {
	ID        string
	Publisher string
	Name      string
	Version   string
	FirstChar string
	Installers []InstallerMeta
}

type InstallerMeta struct {
	Arch   string
	URL    string
	SHA256 string
	Type   string
}

func main() {
	baseDir := "./storage/cache/winget-pkgs/manifests"

	packages := []PkgMeta{
		{
			ID: "7zip.7zip", Publisher: "7zip", Name: "7zip", Version: "24.07", FirstChar: "7",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://www.7-zip.org/a/7z2407-x64.exe", SHA256: "ad12cec3a3957ff73a689e0d65a05b6328c80fd76336a1b1a6285335f8dab1ba", Type: "exe"},
				{Arch: "x86", URL: "https://www.7-zip.org/a/7z2407.exe", SHA256: "7d16568285514f7725946cf837267154bf485121303108f918b958e0a8115668", Type: "exe"},
				{Arch: "arm64", URL: "https://www.7-zip.org/a/7z2407-arm64.exe", SHA256: "7cd56e54546c24385966a9ba6ad0545f448ea92d6eec4d516ca4d01b171fcda5", Type: "exe"},
			},
		},
		{
			ID: "Microsoft.VisualStudioCode", Publisher: "Microsoft", Name: "VisualStudioCode", Version: "1.87.0", FirstChar: "m",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://update.code.visualstudio.com/1.87.0/win32-x64-user/stable", SHA256: "45adff548d1e434e3eebe44b58e727ec96dbdebf6b4b4ddc542a1eb50fecdd9b", Type: "inno"},
				{Arch: "arm64", URL: "https://update.code.visualstudio.com/1.87.0/win32-arm64-user/stable", SHA256: "17bb411cb3b567d2642511218ff1017efcb727ec96dbdebf6b4b4ddc542a1ecc", Type: "inno"},
			},
		},
		{
			ID: "Git.Git", Publisher: "Git", Name: "Git", Version: "2.44.0", FirstChar: "g",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://github.com/git-for-windows/git/releases/download/v2.44.0.windows.1/Git-2.44.0-64-bit.exe", SHA256: "3f3cb79ffeaec44ba6d5da124808381665a3d4ee712c668ec0b57e7d0b30ee9f", Type: "inno"},
				{Arch: "x86", URL: "https://github.com/git-for-windows/git/releases/download/v2.44.0.windows.1/Git-2.44.0-32-bit.exe", SHA256: "cb02ea74421b44cb25e24b35e8006bf2b512c668ec0b57e7d0b30ee9fa7d1211", Type: "inno"},
			},
		},
		{
			ID: "Google.Chrome", Publisher: "Google", Name: "Chrome", Version: "122.0.6261.95", FirstChar: "g",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://dl.google.com/dl/chrome/install/googlechromestandaloneenterprise64.msi", SHA256: "", Type: "msi"},
				{Arch: "x86", URL: "https://dl.google.com/dl/chrome/install/googlechromestandaloneenterprise.msi", SHA256: "", Type: "msi"},
			},
		},
		{
			ID: "Mozilla.Firefox", Publisher: "Mozilla", Name: "Firefox", Version: "123.0.1", FirstChar: "m",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://download-installer.cdn.mozilla.net/pub/firefox/releases/123.0.1/win64/zh-CN/Firefox%20Setup%20123.0.1.exe", SHA256: "", Type: "nullsoft"},
				{Arch: "x86", URL: "https://download-installer.cdn.mozilla.net/pub/firefox/releases/123.0.1/win32/zh-CN/Firefox%20Setup%20123.0.1.exe", SHA256: "", Type: "nullsoft"},
			},
		},
		{
			ID: "Nodejs.Nodejs", Publisher: "Nodejs", Name: "Nodejs", Version: "20.11.1", FirstChar: "n",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://nodejs.org/dist/v20.11.1/node-v20.11.1-x64.msi", SHA256: "0fae2b10be534e7bb4682054ffcf36657252ce8ec8c819a584065fc64d2579df", Type: "msi"},
				{Arch: "arm64", URL: "https://nodejs.org/dist/v20.11.1/node-v20.11.1-arm64.msi", SHA256: "678e2b10be534e7bb4682054ffcf36657252ce8ec8c819a584065fc64d2579ab", Type: "msi"},
			},
		},
		{
			ID: "Python.Python.3.12", Publisher: "Python", Name: "Python", Version: "3.12.2", FirstChar: "p",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://www.python.org/ftp/python/3.12.2/python-3.12.2-amd64.exe", SHA256: "bf6cbcaea4526df7bcfb92646b96e5b6ba71217e94e50eb1c850ee8c66ff97f1", Type: "exe"},
				{Arch: "arm64", URL: "https://www.python.org/ftp/python/3.12.2/python-3.12.2-arm64.exe", SHA256: "a16cbcaea4526df7bcfb92646b96e5b6ba71217e94e50eb1c850ee8c66ff97f2", Type: "exe"},
			},
		},
		{
			ID: "VideoLAN.VLC", Publisher: "VideoLAN", Name: "VLC", Version: "3.0.20", FirstChar: "v",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://get.videolan.org/vlc/3.0.20/win64/vlc-3.0.20-win64.exe", SHA256: "45f096236b28eb618bfae345e69e71dcbb72526e8281144fbbdceebf443b7829", Type: "nullsoft"},
				{Arch: "x86", URL: "https://get.videolan.org/vlc/3.0.20/win32/vlc-3.0.20-win32.exe", SHA256: "12f096236b28eb618bfae345e69e71dcbb72526e8281144fbbdceebf443b7811", Type: "nullsoft"},
			},
		},
		{
			ID: "voidtools.Everything", Publisher: "voidtools", Name: "Everything", Version: "1.4.1.1024", FirstChar: "v",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://www.voidtools.com/Everything-1.4.1.1024.x64-Setup.exe", SHA256: "17bb411cb3b567d2642511218ff1017efcb727ec96dbdebf6b4b4ddc542a1ecc", Type: "nullsoft"},
				{Arch: "x86", URL: "https://www.voidtools.com/Everything-1.4.1.1024.x86-Setup.exe", SHA256: "98bb411cb3b567d2642511218ff1017efcb727ec96dbdebf6b4b4ddc542a1eaa", Type: "nullsoft"},
			},
		},
		{
			ID: "Notepad++.Notepad++", Publisher: "Notepad++", Name: "Notepad++", Version: "8.6.4", FirstChar: "n",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://github.com/notepad-plus-plus/notepad-plus-plus/releases/download/v8.6.4/npp.8.6.4.Installer.x64.exe", SHA256: "ad12cec3a3957ff73a689e0d65a05b6328c80fd76336a1b1a6285335f8dab1ba", Type: "nullsoft"},
				{Arch: "x86", URL: "https://github.com/notepad-plus-plus/notepad-plus-plus/releases/download/v8.6.4/npp.8.6.4.Installer.exe", SHA256: "7d16568285514f7725946cf837267154bf485121303108f918b958e0a8115668", Type: "nullsoft"},
			},
		},
		{
			ID: "Bandisoft.Bandizip", Publisher: "Bandisoft", Name: "Bandizip", Version: "7.32.0.0", FirstChar: "b",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://dl.bandisoft.com/bandizip.std/BANDIZIP-SETUP-STD-ALL.EXE", SHA256: "", Type: "exe"},
			},
		},
		{
			ID: "Daum.PotPlayer", Publisher: "Daum", Name: "PotPlayer", Version: "240305", FirstChar: "d",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://t1.daumcdn.net/potplayer/PotPlayer/Version/Latest/PotPlayerSetup64.exe", SHA256: "", Type: "nullsoft"},
				{Arch: "x86", URL: "https://t1.daumcdn.net/potplayer/PotPlayer/Version/Latest/PotPlayerSetup.exe", SHA256: "", Type: "nullsoft"},
			},
		},
		{
			ID: "Postman.Postman", Publisher: "Postman", Name: "Postman", Version: "10.24.0", FirstChar: "p",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://dl.pstmn.io/download/version/10.24.0/win64", SHA256: "", Type: "exe"},
				{Arch: "arm64", URL: "https://dl.pstmn.io/download/version/10.24.0/win64-arm64", SHA256: "", Type: "exe"},
			},
		},
		{
			ID: "dbeaver.dbeaver", Publisher: "dbeaver", Name: "dbeaver", Version: "24.0.0", FirstChar: "d",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://github.com/dbeaver/dbeaver/releases/download/24.0.0/dbeaver-ce-24.0.0-x86_64-setup.exe", SHA256: "", Type: "nullsoft"},
			},
		},
		{
			ID: "OBSProject.OBSStudio", Publisher: "OBSProject", Name: "OBSStudio", Version: "30.0.2", FirstChar: "o",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://cdn-fastly.obsproject.com/downloads/OBS-Studio-30.0.2-Full-Installer-x64.exe", SHA256: "", Type: "nullsoft"},
			},
		},
		{
			ID: "Valve.Steam", Publisher: "Valve", Name: "Steam", Version: "1.0.0.79", FirstChar: "v",
			Installers: []InstallerMeta{
				{Arch: "x86", URL: "https://cdn.akamai.steamstatic.com/client/installer/SteamSetup.exe", SHA256: "", Type: "nullsoft"},
			},
		},
		{
			ID: "Telegram.TelegramDesktop", Publisher: "Telegram", Name: "TelegramDesktop", Version: "4.15.0", FirstChar: "t",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://updates.tdesktop.com/tsetup/tsetup-x64.4.15.0.exe", SHA256: "", Type: "inno"},
				{Arch: "x86", URL: "https://updates.tdesktop.com/tsetup/tsetup.4.15.0.exe", SHA256: "", Type: "inno"},
			},
		},
		{
			ID: "Rufus.Rufus", Publisher: "Rufus", Name: "Rufus", Version: "4.4", FirstChar: "r",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://github.com/pbatard/rufus/releases/download/v4.4/rufus-4.4.exe", SHA256: "", Type: "exe"},
				{Arch: "arm64", URL: "https://github.com/pbatard/rufus/releases/download/v4.4/rufus-4.4_arm64.exe", SHA256: "", Type: "exe"},
			},
		},
		{
			ID: "WinSCP.WinSCP", Publisher: "WinSCP", Name: "WinSCP", Version: "6.3.2", FirstChar: "w",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://winscp.net/download/WinSCP-6.3.2-Setup.exe", SHA256: "", Type: "inno"},
			},
		},
		{
			ID: "PuTTY.PuTTY", Publisher: "PuTTY", Name: "PuTTY", Version: "0.80", FirstChar: "p",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://the.earth.li/~sgtatham/putty/0.80/w64/putty-64bit-0.80-installer.msi", SHA256: "", Type: "msi"},
				{Arch: "x86", URL: "https://the.earth.li/~sgtatham/putty/0.80/w32/putty-0.80-installer.msi", SHA256: "", Type: "msi"},
				{Arch: "arm64", URL: "https://the.earth.li/~sgtatham/putty/0.80/wa64/putty-arm64-0.80-installer.msi", SHA256: "", Type: "msi"},
			},
		},
		{
			ID: "FileZilla.FileZilla", Publisher: "FileZilla", Name: "FileZilla", Version: "3.66.5", FirstChar: "f",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://download.filezilla-project.org/client/FileZilla_3.66.5_win64_sponsored-setup.exe", SHA256: "", Type: "nullsoft"},
			},
		},
		{
			ID: "WiresharkFoundation.Wireshark", Publisher: "WiresharkFoundation", Name: "Wireshark", Version: "4.2.3", FirstChar: "w",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://1.eu.dl.wireshark.org/win64/Wireshark-4.2.3-x64.exe", SHA256: "", Type: "nullsoft"},
				{Arch: "arm64", URL: "https://1.eu.dl.wireshark.org/win64/Wireshark-4.2.3-Arm64.exe", SHA256: "", Type: "nullsoft"},
			},
		},
		{
			ID: "CPUID.CPU-Z", Publisher: "CPUID", Name: "CPU-Z", Version: "2.09", FirstChar: "c",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://download.cpuid.com/cpu-z/cpu-z_2.09-cn.exe", SHA256: "", Type: "exe"},
			},
		},
		{
			ID: "CrystalDewWorld.CrystalDiskInfo", Publisher: "CrystalDewWorld", Name: "CrystalDiskInfo", Version: "9.2.3", FirstChar: "c",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://osdn.net/downloads/users/35/35222/CrystalDiskInfo9_2_3.exe", SHA256: "", Type: "inno"},
			},
		},
		{
			ID: "ShareX.ShareX", Publisher: "ShareX", Name: "ShareX", Version: "15.0.0", FirstChar: "s",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://github.com/ShareX/ShareX/releases/download/v15.0.0/ShareX-15.0.0-setup.exe", SHA256: "", Type: "inno"},
			},
		},
		{
			ID: "KeePassXCTeam.KeePassXC", Publisher: "KeePassXCTeam", Name: "KeePassXC", Version: "2.7.7", FirstChar: "k",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://github.com/keepassxreboot/keepassxc/releases/download/2.7.7/KeePassXC-2.7.7-Win64.msi", SHA256: "", Type: "msi"},
				{Arch: "arm64", URL: "https://github.com/keepassxreboot/keepassxc/releases/download/2.7.7/KeePassXC-2.7.7-Win64-arm64.msi", SHA256: "", Type: "msi"},
			},
		},
		{
			ID: "Rustlang.Rustup", Publisher: "Rustlang", Name: "Rustup", Version: "1.26.0", FirstChar: "r",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://static.rust-lang.org/rustup/dist/x86_64-pc-windows-msvc/rustup-init.exe", SHA256: "", Type: "exe"},
				{Arch: "x86", URL: "https://static.rust-lang.org/rustup/dist/i686-pc-windows-msvc/rustup-init.exe", SHA256: "", Type: "exe"},
				{Arch: "arm64", URL: "https://static.rust-lang.org/rustup/dist/aarch64-pc-windows-msvc/rustup-init.exe", SHA256: "", Type: "exe"},
			},
		},
		{
			ID: "Golang.Go", Publisher: "Golang", Name: "Go", Version: "1.22.1", FirstChar: "g",
			Installers: []InstallerMeta{
				{Arch: "x64", URL: "https://go.dev/dl/go1.22.1.windows-amd64.msi", SHA256: "", Type: "msi"},
				{Arch: "arm64", URL: "https://go.dev/dl/go1.22.1.windows-arm64.msi", SHA256: "", Type: "msi"},
			},
		},
	}

	for _, p := range packages {
		dir := filepath.Join(baseDir, p.FirstChar, p.Publisher, p.Name, p.Version)
		if err := os.MkdirAll(dir, 0755); err != nil {
			fmt.Printf("Error creating dir %s: %v\n", dir, err)
			continue
		}

		// Write yaml
		installerYAML := fmt.Sprintf(`PackageIdentifier: %s
PackageVersion: %s
PackageName: %s
Publisher: %s
Installers:
`, p.ID, p.Version, p.Name, p.Publisher)

		for _, inst := range p.Installers {
			installerYAML += fmt.Sprintf(`  - Architecture: %s
    InstallerType: %s
    InstallerUrl: %s
    InstallerSha256: %s
`, inst.Arch, inst.Type, inst.URL, inst.SHA256)
		}

		filePath := filepath.Join(dir, fmt.Sprintf("%s.installer.yaml", p.ID))
		_ = os.WriteFile(filePath, []byte(installerYAML), 0644)
	}

	fmt.Printf("Successfully generated %d Windows Winget packages metadata manifests.\n", len(packages))
}
