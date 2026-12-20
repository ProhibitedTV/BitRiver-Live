# Export a channel to BitRiver Studio OS

Use this optional download if you run a Studio OS build with the importer
proposed in [Studio OS PR #18](https://github.com/ProhibitedTV/BitRiver-Studio-OS/pull/18).
The importer is still under review. For a first broadcast in OBS, follow
[First broadcast](../README.md#first-broadcast) instead.

## Download on BitRiver Live

1. Sign in as the channel owner and open **Go live** for the channel.
2. In **2) Stream settings**, expand **Using BitRiver Studio OS?** and
   select **Download Studio OS profile**. You can leave the stream key hidden.
3. Inspect the file before transferring it. Check the server address and
   viewer link. A `localhost` address points to the machine opening the
   file. For a second computer, first configure a reachable ingest address
   and open Live through its public viewer address.

The file contains exactly five fields. They are `schemaVersion`
(`bitriver.studio.ingest/v1`), `provider` (`bitriver-live`), `channelId`,
`rtmpServer` and `viewerUrl`. It excludes the stream key, cookies and login
credentials. The download does not sign you in or start a broadcast.

If the option is missing, confirm that you own the selected channel.
The importer requires a 32-digit hexadecimal channel ID and a preferred
`rtmp://` or `rtmps://` server with the exact path `/live`. The export
accepts hostnames and IPv4, with an optional port. Extra paths, usernames,
query strings, fragments and bracketed IPv6 addresses are unsupported.

## Check the destination on the Studio OS computer

The [reviewed importer](https://github.com/ProhibitedTV/BitRiver-Studio-OS/blob/97047eb1094e4b5a426a63d6f811e51748a896a1/scripts/import-bitriver-live-profile.py)
supports a dry run. Save the download as `studio-profile.json` in the
compatible Studio OS checkout and run this command there.

```sh
python3 scripts/import-bitriver-live-profile.py --profile studio-profile.json --dry-run
```

Check that `targetUrl` is your intended server and `enabled` is false.
A successful dry run confirms the file format. To broadcast, follow the
[companion setup instructions](https://github.com/ProhibitedTV/BitRiver-Studio-OS/blob/97047eb1094e4b5a426a63d6f811e51748a896a1/docs/ECOSYSTEM_INTEGRATION.md)
for separate local key entry and activation. Test on a private system.
Confirm live playback and audio in a second browser and check that the
channel goes offline when you stop. Multi-user publisher isolation and a
complete live relay test remain open.
