# The frozen vectors of the shim's checks (shim/tests/vectors/)

The expected wire bytes and text that the C checks (`shim/tests/test_*.sh`) compare the shim's code against. They are frozen: `testguard.json`
guards the folder, so a change needs a `Test-change:` trailer that names the file and says why the old value was wrong. Never regenerate one
to make a check pass.

(This file belongs in the folder as `vectors/README.md`. It is here because the test guard refuses any write under `shim/tests/vectors/` that the
brief's `Tests:` grant does not name; move it with `git mv` once the grant exists.)

A `.hex` file holds one packet as lower-case hex and a newline. The identity of every request in them: signing key bytes 0..31, epoch bytes
16..31, xuid 0x9000123456789, sequence 7.

| Files | Read by | Made by |
| --- | --- | --- |
| `lighting_request.hex` | `test_lighting.sh` | the Python server's `server/lighting.py`, 2026-11-07 (below) |
| `honk_request.hex`, `honk_reply.hex` | `test_honk.sh` | the Python server's `server/honk.py`, 2026-11-07 (below) |
| `carsel_request.hex`, `carsel_reply_1-5000.hex`, `carsel_reply_0-none.hex`, `carsel_reply_1-none.hex`, `carsel_reply_0-0.hex` | `test_carsel.sh` | the Python server's `server/carsel.py`, 2026-11-07 (below) |
| `honk2_request.hex`, `honk2_reply.hex` | `test_honk.sh` (`--vector2`, `--reply2`) | the Go test `TestHonkV2Vectors` (`native/internal/game/honk_test.go`), d8a2814, 2026-11-18 |
| `mods_request.hex`, `mods_reply.hex` | `test_mods.sh` | the Go tests `TestModsWireRules`, `TestModsReplyVector` (`modsync_test.go`), ae9b4b9, 2026-11-12 |
| `mods_request_v2.hex`, `mods_reply_v2.hex` | `test_mods.sh` | the Go tests `TestModsV2WireRules`, `TestModsReplyV2Vector` (`modsync_test.go`), 187a82b, 2026-11-21 |
| `quickchat_request.hex`, `quickchat_reply.hex` | `test_quickchat.sh` | the Go test `TestQuickchatVectors` (`quickchat_test.go`), 85d5745, 2026-11-14 |
| `eventopts_request.hex`, `eventopts_reply_0.hex`, `_1.hex`, `_2.hex` | `test_event_options.sh` | the Go test `TestEventoptsVectors` (`eventopts_test.go`), 2b871d8 and 3b09909, 2026-11-15 |
| `chat_link.txt` | `test_chat_link.sh`, and the contract in `src/chat_link_wire.h` | the eleven frames of the chat link contract, cf25e1b (v1) and b071a01 (v2); no generator is in the repository |

## The nine made by the Python server (2026-11-07)

`lighting_request.hex`, `honk_request.hex`, `honk_reply.hex`, `carsel_request.hex` and the four `carsel_reply_<hold>-<ms left>.hex` were made on
2026-11-07, right before the Python servers were removed (d93717c), by `shim/tests/vectors/make_vectors.py`. That script imported the server's
`lighting`, `honk` and `carsel` modules, so it could not run after the removal and was deleted. It is in the history (`git show
76b6332:shim/tests/vectors/make_vectors.py`), and so are the modules it needed, up to d93717c (`git show d93717c^:server/honk.py`; the release
v1.2.0 has them too). The C checks compare the request the shim builds with each `*_request.hex` and feed each `*_reply*.hex` to the C parser.
What the script put in them:

- `lighting_request.hex`: the request `test_lighting.c --vector` builds: car 5, flags 7.
- `honk_request.hex`: the request `test_honk.c --vector` builds: car 5, horn off, no press. `honk_reply.hex`: the server's reply to it while one other car
  honks (owner 10, car 6, horn 7, press 300, started 200 ms before, at 10/20/-30); the asking player was owner 9, car 5, and the clock was pinned so the
  age field is exactly 200 ms.
- `carsel_request.hex`: the request `test_carsel.c --vector` builds: state 1, the cars-loaded wait. `carsel_reply_<hold>-<left>.hex`: the server's answer
  to it for hold 1 with 5000 ms left, hold 0 with no deadline (`none`), hold 1 with no deadline and hold 0 with 0 ms left; the asking player was owner 9,
  car 5.

The Go server (`native/internal/game/side.go`, `carsel.go`) keeps the same wire format.

## Regenerating from Go code

A vector a Go test writes is checked by that test on every `go test` (`checkVector` in `native/internal/game/modsync_test.go`), and the same test
rewrites the file when `FH2MP_WRITE_VECTORS=1` is set. For the rows above that name Go tests:

    cd native
    FH2MP_WRITE_VECTORS=1 go test ./internal/game -run 'TestHonkV2Vectors|TestMods|TestQuickchatVectors|TestEventoptsVectors'

then read `git diff shim/tests/vectors` and commit it with the `Test-change:` trailer.

The nine Python-made files have no Go test that builds them yet, so nothing checks them against the Go server today. To regenerate one from Go code,
add a test beside `TestHonkV2Vectors` that builds the packet from the parameters above (`honkTestRequest`, `lightingTestRequest` and the rig of the
carsel tests are there to start from) and calls `checkVector(t, "<file>", packet)`; run it once with `FH2MP_WRITE_VECTORS=1`, check that the shim's C
check agrees, and say in the commit which bytes changed and why.
