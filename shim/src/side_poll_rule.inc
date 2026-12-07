/* Side-channel poll backoff (digest triage 2026-12-06; tested natively by tests/test_side_poll.sh). The lighting (every 100 ms), mods (200 ms, 50 ms while a
 * NOS burns) and horn (100 ms, 50 ms while one sounds) workers poll the game server's side channels, and the server answers every poll it can
 * authenticate (native/internal/game/side.go, modsync.go). One it cannot (a session the server does not match it to) or one whose replies do not come
 * back (UDP blocked) used to go on at that rate for the whole game. After SIDE_QUIET_MS without a valid reply a worker polls every SIDE_QUIET_GAP_MS; the
 * first valid reply brings its own rate back. A change to send (a horn pressed, NOS, the lightbar switch) still goes out at once. */
#ifndef SIDE_POLL_RULE
#define SIDE_POLL_RULE
#define SIDE_QUIET_MS 60000u
#define SIDE_QUIET_GAP_MS 2000u

/* `heard`: the tick of the last valid reply, or of the start of this stretch of polling when none came in it yet (0: polling has not started). */
static int side_quiet(unsigned long long now, unsigned long long heard)
{
    return heard && now - heard >= SIDE_QUIET_MS;
}

/* -> the wait before the next poll: the worker's own `gap` until the channel has been quiet for SIDE_QUIET_MS, then SIDE_QUIET_GAP_MS */
static unsigned long long side_poll_gap(unsigned long long gap, unsigned long long now, unsigned long long heard)
{
    return side_quiet(now, heard) && gap < SIDE_QUIET_GAP_MS ? SIDE_QUIET_GAP_MS : gap;
}
#endif
