# TeamSpeak3 Plugin SDK for Golang

This library allows developers to write plugins for the TeamSpeak3 client in
Go.

Note that its current functionality is limited. A huge part has not been 
implemented yet but this should be enough to interact with the chat or set up
automations.

## Requirements

- Go, at the version `go.mod` declares or newer.
- A working C compiler suite.
- The [TeamSpeak3 Plugin SDK](https://github.com/teamspeak/ts3client-pluginsdk) headers, fetched by:

    ```sh
    go generate ./gen_pluginsdk.go
    ```

    That unpacks the SDK the code targets into `pluginsdk/`, and the cgo directives find it
    there. To build against an SDK copy in another place, export its `include/` directory in
    `CGO_CPPFLAGS` (for example `-I/path/to/your/sdk/copy/include/`); those flags take
    precedence over the fetched copy.

## Building a plugin

Each plugin directory has an `install.sh` that builds it with `-buildmode=c-shared` into
`~/.ts3client/plugins/`. The TeamSpeak client only loads plugins built that way.

## License

This library has been licensed under the BSD 3-Clause License in hopes to keep
it entirely compatible with the original TeamSpeak3 Plugin SDK.

There are known open-source licensing complications in regards to the
TeamSpeak3 Plugin SDK itself (see [ts3client-pluginsdk#3]) which I am trying
to comply with on best efforts and with best intentions in mind. If a
violation of copyright or license exists in this repository, do contact me
either via GitHub issues or via the e-mail used for my Git commits.

[ts3client-pluginsdk#3]: https://github.com/TeamSpeak-Systems/ts3client-pluginsdk/issues/3
