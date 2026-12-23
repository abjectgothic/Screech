# Screech

Drop in a WAV or ProRes MOV. Get back a 48 kHz, 24-bit WAV with a mono mix on one channel and SMPTE timecode (LTC) on the other.

- The original is never changed, and existing files are never overwritten.
- Video sets its own frame rate. For a WAV you pick it.
- Every export is read back off disk and checked before it counts as done.
- Drop in a file that's already striped to see its start time, rate and channel. Its timecode is kept out of the new mix.

## Build

Needs only [Go](https://go.dev). No Visual Studio or Xcode.

    go run .          # try it on this machine (Windows or Mac)
    go test ./core    # check the timecode code
    ./build.sh        # make dist/Screech.exe and dist/Screech-Mac.zip

`cmd/screechcli` is the same thing without a window, for scripts:

    go run ./cmd/screechcli -start 01:00:00:00 -ltc right opener.mov

## Layout

- `core/` reads files, makes and reads timecode, exports and checks.
- `app.go`, `view.go`, `draw.go` are the window.

Fonts: Barlow and JetBrains Mono, both under the SIL Open Font License (see `assets/`).
