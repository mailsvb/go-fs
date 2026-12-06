# go-fs

**Every file protocol, one folder, one binary.**

go-fs serves one folder over FTP and FTPS, SFTP, HTTP and HTTPS, WebDAV, an
S3 compatible API and TFTP, with one list of accounts across all of them. It
is a single statically linked Go binary, configured from one TOML file that
reloads without dropping a connection, and edited from a web interface the
HTTP server serves to its admins.

## Why go-fs

- **One tree, every client.** FTP, SFTP, HTTP, WebDAV, S3 and TFTP all see the
  same files. An account is set up once, with one password, and lists the
  protocols it may use. Writes over HTTP and S3 can be made conditional
  on an ETag and replace the file atomically, so programs that keep one file
  in step cannot overwrite each other.
- **Change it live.** Edit the file or use the admin page. Accounts, rights
  and limits change on the running servers, and a download in progress
  finishes.
- **More than a file server.** An OCI container registry, rpm and F-Droid
  repositories that update themselves, a music library that Jellyfin and
  OpenSubsonic clients play from, internet radio stations kept on a Radio
  page, a Home Assistant card that plays both on Sonos speakers and controls
  them, and VM disks that QEMU attaches over NBD.
- **A real browser UI.** A built-in viewer for PDF, Word, Excel, PowerPoint,
  text and images that needs nothing from the web, video playback, an audio
  player that keeps playing while you browse, play on Sonos speakers, share
  links, a trash, folder
  downloads, fetch from a URL (the video or audio of a YouTube link too, with
  yt-dlp), send to SFTP, SMB or Artifactory (in a
  Cryptomator vault if you like), and scheduled two-way sync.
- **Safe by default.** Listens on `127.0.0.1` only, generates its own
  certificates and host key, offers bearer tokens for scripts, and only
  installs updates that carry a valid signature.

## Get it

Every [release](https://github.com/mailsvb/go-fs/releases) has an rpm for
Linux x86_64, an msi for Windows x64 and a binary for macOS on Apple silicon.
The rpm and the msi install go-fs as a
service, with its configuration and data in `/var/lib/go-fs` or
`C:\ProgramData\go-fs`, ready to start ([details](docs/INSTALL.md)). On openSUSE and SLES (Fedora and RHEL:
see the [package page](https://mailsvb.github.io/go-fs/)):

```sh
sudo zypper addrepo https://mailsvb.github.io/go-fs/rpm/go-fs.repo
sudo zypper refresh && sudo zypper install go-fs
# → http://127.0.0.1:8080/?go-fs=admin, log in as admin / admin
```

On Windows:

```powershell
msiexec /i go-fs-<version>-x64.msi   # offers to open the admin page when done
```

As a container, for linux/amd64, with yt-dlp and ffmpeg for Fetch
([details](docs/INSTALL.md#linux-docker)):

```sh
docker run -d -p 127.0.0.1:8080:8080 -v go-fs-data:/var/lib/go-fs ghcr.io/mailsvb/go-fs:latest
```

## Run it

```sh
go-fs                      # writes go-fs.toml at the first start → http://127.0.0.1:8080/?go-fs=admin
$EDITOR go-fs.toml         # set the folders and the accounts
go-fs -check               # report problems in it
```

A first start that finds no configuration file writes the documented starter
configuration there, `go-fs.toml` beside it unless `-config` names another,
and serves from it. The starter configuration serves HTTP alone, on `127.0.0.1:8080`, from
folders under `/var/lib/go-fs`. Point them at a folder the account running
go-fs may write to, then switch on more servers and add accounts in the file
or on the admin page. Every key is explained in
[`go-fs.example.toml`](go-fs.example.toml).

> **Security note:** the starter configuration has an account `admin` with the
> password `admin`, and go-fs warns about it at every start until it is
> changed. The configuration file holds every password and key, so keep it
> `chmod 600`.

## Learn more

| Document | Covers |
| --- | --- |
| [Install and run](docs/INSTALL.md) | rpm, msi, command line flags, persistent data, self-update |
| [Configuration](docs/CONFIGURATION.md) | folders, reloading, accounts, admin interface, defaults, TLS |
| [Protocols](docs/PROTOCOLS.md) | FTP, SFTP, HTTP, WebDAV, bearer tokens, S3, TFTP, supported standards |
| [VM disks over NBD](docs/NBD.md) | the Disks page, certificates, QEMU and libvirt, space and locking |
| [Container registry](docs/REGISTRY.md) | pushing and pulling images, multi-platform tags |
| [Repositories](docs/REPOSITORIES.md) | rpm and F-Droid repositories, Jellyfin and OpenSubsonic music libraries, radio repositories and the Radio page |
| [Home Assistant](docs/HOMEASSISTANT.md) | the go-fs card: radio and music on Sonos speakers, controlling the speakers, the API |
| [Browser](docs/BROWSER.md) | browser login, document viewer, audio and video, MP3 tags and volume, trash, folder download, share links, play on Sonos, fetch from URL |
| [Remote servers](docs/REMOTE-SERVERS.md) | send to SFTP, SMB or Artifactory, Cryptomator vaults, sync |
| [Logging](docs/LOGGING.md) | log levels and format, reading the log |
| [Development](docs/DEVELOPMENT.md) | building, versioning, releases |

## License

[Apache 2.0](LICENSE).
