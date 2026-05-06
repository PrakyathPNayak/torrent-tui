# torrent-tui

A terminal user interface for downloading and managing BitTorrent files, written in Go. Torrent-tui allows you to search, monitor, and configure your torrents right from the command line, providing an efficient alternative to heavy graphical clients.

## Features

* Fast and lightweight BitTorrent client in the terminal
* Real time progress monitoring
* Keyboard driven interface

## Installation

Ensure you have Go installed on your system.

To build the project, run the following command in the root of the repository:

    go build -o torrent-tui ./cmd/torrent-tui

To run the application directly, use:

    go run ./cmd/torrent-tui/main.go

## Usage

After building the binary, you can run the executable from your terminal. Provide the path to a torrent file or a magnet link to start downloading.

    ./torrent-tui <path_to_torrent_or_magnet_link>

## Contributing

Contributions are welcome. Please open an issue or submit a pull request with your changes.

## License

Please refer to the repository source for licensing details.
