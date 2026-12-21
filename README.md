# xChaos

Play Xbox **System Link** games with friends over the internet, as if every console were plugged into the same switch. Built for a small group (4–8 players) playing games like *Splinter Cell: Chaos Theory* on original Xbox and Xbox Series X|S (backward compatibility).

- **Mac (Apple Silicon) and Windows** players play together (64-bit Windows 7 or newer).
- **No server to rent.** One player creates a room on their PC; everyone else types in a short join code.
- **Full troubleshooting console.** Every player's ping to every other player, Xbox IP conflicts, Wi-Fi warnings, packet loss, a live packet trace, and plain-English fixes.
- **Locked down.** Only System Link traffic to and from Xboxes crosses the tunnel, and everything is encrypted. See [SECURITY.md](SECURITY.md).

## How it works

Each player runs xChaos on a PC wired to the same router or switch as their Xbox. xChaos listens for the Xbox's System Link packets, encrypts them, and sends them to the other players. Their copies of xChaos put the packets onto their home networks, addressed only to their own Xbox. The consoles think they're on one big LAN.

```
Xbox ── router ── PC (xChaos)  ⇄  internet  ⇄  PC (xChaos) ── router ── Xbox
```

Players connect to each other directly when their routers allow it, and through the room owner's PC when they don't. xChaos picks the path automatically and shows which one each pair uses.

## Install

Download the right file from the [Releases](../../releases) page:

| You have | Download |
|---|---|
| Mac with Apple Silicon (M1 or newer), macOS 12+ | `xChaos-mac-arm64.zip` |
| Windows 10 or 11 (64-bit) | `xChaos-windows-x64.exe` |
| Windows 7, 8 or 8.1 (64-bit) | `xChaos-windows7-x64.exe` |

**Windows:** open the downloaded .exe. The first time, Windows SmartScreen may say *"Windows protected your PC"*. Click **More info → Run anyway** (xChaos isn't code-signed). xChaos then installs itself for your Windows user, with no administrator rights needed: it adds **xChaos** to the Start menu and starts from there, so you can delete the downloaded file. To update, just open a newer download: it replaces the installed copy and keeps your settings. (To run it without installing, start it with `--portable`.)

xChaos also needs [Npcap](https://npcap.com/#download), the free packet driver Wireshark and XLink Kai also use. If you've used XLink Kai on that PC, you already have it. Npcap's license doesn't allow bundling it, so if it's missing, xChaos shows an **Install Npcap** button: it downloads the official installer from npcap.com, checks that Nmap Software signed it, and opens it. Click **Yes** if Windows asks, keep the default options and click **Install**. xChaos carries on by itself when it's done.

**Mac:** unzip and drag **xChaos** to Applications. The first time you open it, macOS says it can't check xChaos for malicious software, because it isn't from the App Store or a paid Apple developer account. Open **System Settings → Privacy & Security**, scroll down, and click **Open Anyway**. (On macOS 14 and older, you can instead right-click the app and choose **Open**.) If xChaos says it can't capture packets, click **Grant capture access** in the console. It asks for your Mac password and lasts until you restart.

## Use

Open xChaos. Its console opens in your web browser.

Closing the browser doesn't stop xChaos: it keeps running, with an **xChaos icon (an X with a ring)** in the Mac menu bar at the top right of the screen, or in the Windows notification area next to the clock. Its menu has **Open xChaos Console**, **Start**, **Restart**, **Stop** and **Quit xChaos**, and shows whether you're connected. On Windows, a left click on the icon opens the console. Windows 11 may tuck new icons under the **^** arrow; drag it onto the taskbar to keep it in view. Opening the app again also brings the console back.

1. **Settings:** enter your **gamertag**. Everyone in the room sees it.
2. **Wire up:** plug your PC and your Xbox into the same router or switch with Ethernet. Wi-Fi on the PC side almost never works for System Link.
3. **Create or join a room:**
   - **Creating:** open **Overview › Room**, choose *Create a room*, press **Save**, then **Start**. You're the **room owner**, and **Overview › Room** shows your **join code**, e.g. `KQM4-XPA9-FDRW-T3HX`. Text it to your friends, or scan the QR code next to it to get it onto your phone first. xChaos asks your router to open the room's port automatically, which works on most home routers. If yours refuses, Overview › Room links to a step-by-step guide that fills in your own numbers.
   - **Joining:** open **Overview › Room**, choose *Join a room*, type the code the room owner sent you, press **Save**, then **Start**. Upper/lower case and dashes don't matter, and typos are caught right away. Got the code on your phone? Press **Paste the code from my phone**, scan the QR code, and paste it there: your PC joins without any retyping. The phone must be on the same Wi-Fi, and the first time, Windows may ask to let xChaos through the firewall (allow it on private networks).
4. **Play:** on each Xbox, open the game's System Link menu. Everyone's games should appear.

**From your phone:** Settings › Phone shows a QR code that opens the whole console on your phone over your home Wi-Fi. It stays on across launches until you turn it off.

Your settings, including your gamertag and codes, are saved on your computer and load automatically every launch. **Settings → Reset to defaults** puts them back.

### Several Xboxes in one house

One xChaos client handles up to 8 Xboxes, so a whole house can play on one PC or Mac. Plug every console into the same router or switch as the computer running xChaos. Each one is detected when it opens System Link, and they all appear in your row of the player list. Your own consoles talk to each other directly over your home network, as usual, and only traffic to other players goes through xChaos. Each Xbox needs its own IP address, which your router normally hands out automatically. More than 4 Xboxes per house needs the room owner to run xChaos 0.1.2 or later.

### Room owner vs. game host

These are two different roles, and only one affects gameplay:

- **The room owner** (whoever created the xChaos room and shares the join code) just introduces players to each other. Once players are connected directly, their game traffic doesn't pass through the room owner's PC at all. It only does if a pair is shown as *Relayed*.
- **The game host** (whoever creates the match on their Xbox) is the one with host advantage, exactly as on original Xbox Live and in XLink Kai. That console plays with zero lag, and everyone else plays at their ping to it. xChaos can't remove that; it's how the game works.

The **Overview** tab's **Ping** page helps you pick: under the grid, **Best host** ranks players by how far their farthest opponent would be. The top player is the fairest game host. If anyone is *Relayed*, it also helps if the room owner and the game host are the same person.

### Uninstalling

- **Windows:** open **Settings → Apps → Installed apps**, find **xChaos** and choose **Uninstall**. Or, in the xChaos console, go to **Settings → Uninstall xChaos…**. Both close xChaos and remove the program and its Start menu shortcut.
- **Mac:** quit xChaos (menu-bar icon → **Quit xChaos**) and drag it from Applications to the Trash.

Your settings (gamertag, join codes) are kept, so reinstalling brings them back. To remove them too, delete the `xChaos` folder in `%APPDATA%` on Windows, or `~/Library/Application Support/xChaos` on a Mac.

## Troubleshooting

Start with the **Overview** tab. Its **Alerts** page lists each problem with a suggested fix; the counts on the page button tell you when there's something to read. Common ones:

| Symptom | Likely cause |
|---|---|
| "IP address conflict" | Two players' Xboxes have the same LAN IP (e.g. both 192.168.1.101). One of you changes it: a DHCP reservation on your router, or a manual IP on the Xbox. |
| Xbox "not detected" | The Xbox isn't on the same wired network as the PC, or the game's System Link screen isn't open yet. Or enter the Xbox's MAC in Settings. |
| Friend stuck on "Connecting…" | The room's port isn't open. Overview › Room → **Step-by-step setup guide**. |
| "CGNAT" warning on Overview › Room | The room owner's internet provider shares addresses, so nobody can connect in. Let someone else create the room. |
| High ping / loss between two players | Shown in the ping grid. Wi-Fi, a busy connection, or a relayed path. |
| Windows Security says xChaos is a trojan (e.g. *Bearfoos.A!ml*) | A false alarm. A name ending in **!ml** means Defender's machine-learning model guessed; it's common for small programs that aren't code-signed. Only download xChaos from this repository's Releases page, and check that the file's SHA-256 matches the one shown there. Then update to the newest xChaos, or in **Windows Security → Virus & threat protection → Protection history**, choose the xChaos entry → **Actions → Allow**. |

**Log → Download diagnostics** saves a file (your join code removed) that you can send to whoever is helping you.

To explore the console without consoles or friends, run `xchaos demo` from a terminal. It simulates four players with some deliberate problems.

## Run your own always-on server (optional)

Instead of a player creating the room, you can run the room server on a VPS or a Raspberry Pi. Releases don't include a Linux build, so build one with `scripts/build.sh` (see below), which makes `dist/xchaos-server-linux-x64` and `-arm64`:

```
xchaos server --public 203.0.113.10 --code-file code.txt
```

It prints the join code to share. `--code-file` keeps the same code across restarts, and `--admin-key` lets a player kick/lock from their console.

## Build from source

Needs Go (any recent version). There are no third-party dependencies.

```
go test ./...
go run . demo
scripts/build.sh                                     # everything into dist/
GO_LEGACY=~/go/bin/go1.20.14 scripts/build.sh        # plus the Windows 7/8 builds
```

`scripts/build.sh` also makes Linux server and Windows ARM builds; Windows 7/8 builds need **Go 1.20.x**, the last Go version that supports them, so the code avoids newer language features (CI checks this). Releases ship `xChaos-windows-x64.exe`, `xChaos-windows7-x64.exe` and `xChaos-mac-arm64.zip`. To release, create a GitHub release with a tag like `v0.1.3` matching `AppVersion` in `internal/proto/messages.go`; GitHub Actions builds the files and attaches them.

| Folder | What's there |
|---|---|
| `internal/proto` | Wire format, encryption, join codes |
| `internal/frame` | Ethernet parsing and the security filter |
| `internal/server` | Session server: introductions, relay, host controls |
| `internal/client` | Player engine: capture ↔ peers, paths, pings, reports |
| `internal/capture` | Packet capture: BPF on Mac, Npcap on Windows |
| `internal/portmap` | Automatic router setup (UPnP / NAT-PMP) |
| `internal/app` | Settings, start/stop, diagnostics and alerts |
| `internal/web` | The browser console (local only) |
| `internal/demo`, `internal/sim` | Simulated players and Xboxes for the demo and tests |

## Credits

Console icons: [Solar](https://solar-icons.dev) by 480 Design.
