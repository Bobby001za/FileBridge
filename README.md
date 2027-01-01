<p align="center">
  <a href="#download"><img src="screenshots/banner.png" alt="Space Bridge Link: move files between your PC and phone. Get the app." width="100%"></a>
</p>

# Space Bridge Link

**A free app for Windows and Android that does two jobs:**

1. **Moves files between your PC and your phone.** Photos, videos, music, documents, whole folders, anything,
   in both directions, over your own Wi-Fi. No cable, account or cloud.
2. **Shows what is filling up your storage**, as a clear bar graph, on each device.

You install it on both devices, pair them once, and each one then shows up in the other's sidebar like a drive.

## Download

| | File | Works on |
|---|---|---|
| **Windows** | [**Download SpaceBridgeLink.exe**](https://github.com/Bobby001za/FileBridge/raw/main/downloads/SpaceBridgeLink.exe) | Windows 10 and 11 |
| **Android** | [**Download SpaceBridgeLink.apk**](https://github.com/Bobby001za/FileBridge/raw/main/downloads/SpaceBridgeLink.apk) | Android 8 or newer, 64-bit ARM (most phones) |

Version 1.2.0. This is an early version: so far it has been tested in a desktop browser, in Wine and in an Android
emulator, not yet on a wide range of real PCs and phones. If something looks wrong, please
[open an issue](https://github.com/Bobby001za/FileBridge/issues).

## What it looks like

**Sending videos to a phone.** The bridge fills up as the files cross.

![The Windows app showing a photo grid, with a bridge on the right filling up while videos are sent to a phone](screenshots/pc-sending.jpg)

**On the phone:** pick files and send them, see what is using your space, and switch between dark and light.

![Three phone screens: choosing photos to send, the storage bar graph, and the home screen in light mode](screenshots/phone.jpg)

**Dark is the night side of the planet, light is the day side.** Switching between them is a sunrise.

| Dark | Light |
|---|---|
| ![Home screen on Windows in dark mode, over a planet at night](screenshots/pc-home-dark.jpg) | ![Home screen on Windows in light mode, over clouds seen from space](screenshots/pc-home-light.jpg) |

The screenshots use sample files.

## What it does

- **Feels like File Explorer.** Sidebar, address bar, list and tile views, drag and drop, and the usual keyboard shortcuts.
- **Keeps files private.** They go straight from one device to the other, encrypted. Nothing is uploaded.
- **Looks after your files.** Each one is checked after it arrives, a dropped connection carries on where it
  stopped, and nothing is ever overwritten.
- **Explains your storage.** Space by type, then your biggest folders, files and (on Android) apps. It only looks; it
  never deletes anything.
- **Liquid glass over a live view from orbit.** It rests when you do, and *Settings* can keep it still.

## Install

**Windows**

1. Download and open `SpaceBridgeLink.exe`. There is no installer.
2. Windows may say it doesn't recognise the app, because it isn't code-signed. Choose *More info > Run anyway*.
3. When Windows Firewall asks, allow **private networks**. Otherwise your phone can't reach the PC.

**Android**

1. Download and open `SpaceBridgeLink.apk`, and allow installing from that source when asked.
2. Allow access to all files, so the app can show and send them.
3. Usage access is optional. It adds app sizes to the storage graph.

You can check your downloads against [`downloads/SHA256SUMS.txt`](downloads/SHA256SUMS.txt).

**Had FileBridge before?** This is the same app with a new name. On Android it installs over the old one. On Windows, delete
`FileBridge.exe` and use the new file. Your paired devices and settings are kept,
including the folder your files are saved in.

## Use

1. Open Space Bridge Link on both devices, on the same Wi-Fi.
2. Choose *Pair a device*, pick the other one, and check that both screens show the same code. You only do this once.
3. Select files and press *Send*. On Windows you can also drop files in from File Explorer. On Android you can
   use *Share > Send with Space Bridge Link* in any app.

Received files are saved in `Downloads/Space Bridge Link`. You can change that in *Settings*.

**Devices don't see each other?** Type the address shown under *Pair a device*. Guest and office Wi-Fi often
blocks devices from talking to each other; using the phone's hotspot works instead.

## For developers

The code still uses the project's first name, FileBridge, in places.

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
