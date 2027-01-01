# FileBridge

Move photos, videos, audio, documents, whole folders and anything else between a Windows PC and an
Android phone, and see what is using the space on each one.

- **Laid out like File Explorer.** Sidebar, address bar, command bar, Details and Tiles views, the
  same keyboard shortcuts. Paired devices sit in the sidebar like drives.
- **Made of glass, seen from orbit.** Panels bend and frost a live view of a planet's horizon. Light mode is
  the day side, dark mode the night side, and switching is a sunrise. It rests when you do, and
  *Settings* can keep it still.
- **Direct and private.** Files go straight across your Wi-Fi, encrypted. No account, cloud or internet.
- **Careful with files.** Every file is checked after it arrives, dropped connections resume where
  they stopped, and nothing is ever overwritten.
- **Storage.** A bar graph by type, then the biggest folders, files and (on Android) apps. It only reads;
  it never deletes.

## Download

- **Windows:** [FileBridge.exe](https://github.com/Bobby001za/FileBridge/raw/main/downloads/FileBridge.exe)
- **Android:** [FileBridge.apk](https://github.com/Bobby001za/FileBridge/raw/main/downloads/FileBridge.apk)

Version 1.1.0. Tested so far with Wine and an Android emulator, not yet on a
physical PC or phone. Checksums are in `downloads/SHA256SUMS.txt`.

## Install

**Windows 10/11:** run `FileBridge.exe`. It isn't code-signed, so SmartScreen may warn: *More info > Run anyway*.
When Windows Firewall asks, allow **private networks**; otherwise the phone can't reach the PC.

**Android 8+ (64-bit ARM):** open `FileBridge.apk` and allow installing from that source. The app then asks
for access to all files. Usage access is optional and adds app sizes to the graph.

## Use

1. Open FileBridge on both devices, on the same Wi-Fi.
2. Choose *Pair a device*, pick the other one, and check both screens show the same code. Once only.
3. Select files and press *Send*. On Windows you can also drag them onto the device in the sidebar or drop
   them in from File Explorer. On Android you can use *Share > FileBridge* in any app.

Received files are saved in `Downloads/FileBridge` (change it in Settings).

**Devices don't see each other?** Type the address shown under *Pair a device*. Guest and office Wi-Fi often
blocks devices from talking to each other; the phone's hotspot works instead.

## Code

| Folder | What it is |
|---|---|
| `core/engine` | Discovery, pairing, transfers, file browsing, storage scanner, and their tests |
| `core/ui` | The interface both apps show |
| `core/cmd/filebridge` | Program entry, Windows window |
| `android` | Android app: runs the engine in a service and shows the interface |

`./build.sh` builds both into `dist/`. To sign the Android app, create `android/signing.properties` with
`storeFile`, `storePassword`, `keyAlias` and `keyPassword`. Updates only install over an app signed with the
same key, so keep it safe.

Ports: TCP 47811 for devices, UDP 47810 for discovery. The interface itself is only reachable from the same device.

The display typeface is Mona Sans, under the SIL Open Font License (`core/ui/display-font-OFL.txt`).
