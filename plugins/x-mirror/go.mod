module github.com/Misaki-Project/Elythia/plugins/x-mirror

go 1.27.4

require (
	github.com/elythia-network/elythia v0.0.0
	github.com/jackc/pgx/v5 v5.9.2
)

replace github.com/elythia-network/elythia => ../..

require (
	github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview v0.0.0 // indirect
	github.com/blezek/tga v0.0.0-20150626111426-80720cbc1017 // indirect
	github.com/elythia-network/mfm v0.1.0 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.2 // indirect
	github.com/kovidgoyal/go-parallel v1.1.1 // indirect
	github.com/kovidgoyal/go-shm v1.0.0 // indirect
	github.com/kovidgoyal/imaging v1.8.21 // indirect
	github.com/rwcarlsen/goexif v0.0.0-20190401172101-9e8deecbddbd // indirect
	golang.org/x/image v0.45.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.49.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)

replace github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview => ../fxtwitter-preview
