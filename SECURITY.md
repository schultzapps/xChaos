# xChaos security

xChaos joins several home networks into one virtual LAN. The goal is that this creates **no new way into anyone's home network** beyond what System Link itself needs, even if another player's PC is compromised.

## Threat model

| Who | Assumption |
|---|---|
| Players | Semi-trusted friends. A player's PC may be compromised without them knowing, so other players' networks must stay protected from it. |
| Strangers on the internet | Can send anything to the host's open port, and may sniff traffic on public networks. |
| Web pages in your browser | Can try to talk to xChaos's local console. |

## What protects your home network

**Only Xbox System Link traffic is forwarded, in both directions.**

- *Outgoing:* only frames **from your Xbox** (detected or entered by MAC), and only System Link: UDP (and optionally TCP) on port 3074, either broadcast or addressed to another player's Xbox. Everything else stays home, including your Xbox's Xbox Live traffic, DHCP, ARP, IPv6, and anything from your PC or other devices.
- *Incoming:* every frame from another player is checked before it reaches your network:
  - it must come from a MAC address bound to **that** player's Xbox (the server refuses to let two players claim the same MAC)
  - it must not claim to come from any device on your own network (your router, your PC, …)
  - it must be addressed to **your Xbox** or be a System Link broadcast; nothing can be addressed to your router, PC, printer or other devices
  - it must be IPv4 UDP/TCP on an allowed port. No ARP (unless you turn it on), no DHCP, no IPv6, no VLAN tags
  - rate limits per player (2,500 packets/s and 2 MB/s) stop flooding
- Blocked frames are counted per player and reason, and a player whose frames keep getting blocked as spoofed triggers a red alert in your console.

**Encrypted and authenticated.** All xChaos traffic uses AES-256-GCM.
- Keys come from X25519 key exchange mixed with the session secret, so even someone who knows the join code can't read other players' traffic.
- Each pair of players has its own key.
- Replayed, forged or tampered packets are dropped.

**Joining.** Joining needs the session secret.
- **Full links** carry a random 128-bit secret.
- **Join codes** (`KQM4-XPA9-FDRW-T3HX`) are short enough to text, so they carry a 43-bit random key. That key is stretched with PBKDF2-HMAC-SHA256 (200,000 rounds), so every guess costs the guesser the same work as one real join.
- The server limits join attempts per address and answers failed attempts with a tiny reply, so it can't be used to amplify attacks.
- The host's console warns when wrong-code attempts pile up.
- Online guessing of a join code is hopeless. Offline guessing needs a captured join packet plus years of GPU time. If that worries you, share the full link instead.
- Room owners can **lock** the room once everyone is in, **kick** players, and make a **new join code** at any time (connected players stay connected).

**Router setup (UPnP / NAT-PMP)** is only used while hosting, and only:
- for the one hosting UDP port, pointed at this PC
- with your router (requests go only to private, local addresses; redirects are never followed)
- for a limited time: the opening is renewed while hosting and removed when you stop

You can turn it off in Settings and forward the port by hand instead.

**The local console** (the page in your browser) is protected against other websites:
- It listens on 127.0.0.1 only, and requests with an unexpected `Host` header are refused, which blocks DNS rebinding.
- Every request needs a random per-launch key, kept in a `SameSite=Strict`, `HttpOnly` cookie. The app hands it to your browser when it opens the console.
- Changes also require a custom header and a same-origin `Origin`.
- A strict Content-Security-Policy is set, framing is refused, and nothing is loaded from the internet.
- Gamertags and everything else other players send are shown as plain text, never as HTML.

**Pasting a join code from your phone** (the QR code on Overview › Room, under *Join a room*) opens a second, tiny page that your phone reaches over your home Wi-Fi:
- It's open only while *Join a room* is showing, and closes after a join, when you leave Overview › Room or switch to *Create a room*, or after 10 minutes. If the page is still showing then, a new QR code with a new key replaces it.
- It listens only on your PC's private home-network address (192.168.x.x, 10.x.x.x, 172.16–31.x.x) and refuses to start on a public one.
- It can only accept a join code: it can't reach your settings, kick players or anything else in the console.
- The QR code carries a fresh random key, needed for every request; 20 wrong keys close the page. The same `Host` check, headers and Content-Security-Policy apply as on the console.
- It uses plain http, so the join code crosses your Wi-Fi unencrypted. That's fine on your own home network; don't use it on shared or public Wi-Fi.

**Using the console from your phone** (Settings › Phone) serves the full console a second time, on your PC's private home-network address:
- It's off until you turn it on. Then it stays on, with the same link, every time xChaos runs, until you press Turn off; turning it on again makes a new key, so old links stop working.
- The phone gets its own random key (not the PC's), handed over by the QR code and kept as a cookie, the same way the PC's console signs in. Anyone with that link on your Wi-Fi can control xChaos, so treat it like a house key.
- Uninstalling, installing drivers and turning phone access on or off only work on the PC.
- It uses plain http on your home network: don't leave it on when your PC is on shared or public Wi-Fi.

**What xChaos contacts:**
- the session: the host, and the other players
- your own router, while hosting with automatic setup on
- `api.ipify.org`, only when you click **Detect** to look up your public IP
- `api.github.com`, only when you click **Check for updates** in Settings › App, to read the latest release. Nothing is downloaded or installed: the console links you to the release page on GitHub.

There's no telemetry, no account, and no automatic update check or auto-update.

## Known limits

- **Anyone with the join code can join** while the room is unlocked. Share it privately and lock the room once everyone's in.
- **Players see each other's internet IP address** (needed for direct connections). **Relay only** in Settings hides yours from other players, but the room owner always sees it.
- **Your Xbox still receives System Link traffic from other players' Xboxes.** That's the point, but a bug in a game's network code could in theory be exploited by a malicious player. Play with people you trust.
- **Mac packet capture:** *Grant capture access* lets members of the macOS "admin" group capture network traffic until the next restart. Wireshark's ChmodBPF does the same permanently.
- **Windows** relies on the Npcap driver, which you install from npcap.com.
- Releases are not code-signed (no paid certificates), so verify downloads against `SHA256SUMS` on the release page.

## Reporting a problem

Open a GitHub issue. For anything sensitive, contact the maintainer privately first (e.g. a GitHub security advisory on this repository).
