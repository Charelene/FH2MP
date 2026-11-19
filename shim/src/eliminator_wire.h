/* FH2MP Eliminator side channel v1 (DRAFT — groundwork).
 * The framing is Trinculo54's (Avalon), PR 512; the 28-byte player block of the reply was added with the referee.
 *
 * The Eliminator is a battle-royale mode run by the server inside an Online Free Roam world
 * (see docs/eliminator/design.md). Its FH2MP-specific state — join/leave, challenge/accept,
 * car-drop claims, eliminations, the shrink clock — rides a side channel on the game port,
 * exactly like lighting (FH2MPLT1) and honk (FH2MPHN1): the same 11-byte side header, a magic,
 * the player's xuid + sequence + ticket epoch + car, and an HMAC-SHA256 over the payload.
 *
 * The transport and the ticket (server address, HMAC key, xuid, epoch) come from the lighting
 * feature (lighting_sync.inc): this header only defines the Eliminator framing on top of them.
 *
 * Framing (same discipline as lighting/honk): a fixed 58-byte base, then (reply only) 28 bytes about
 * the asking player and the drop records, then the 32-byte MAC over everything before it. Bytes 9-10
 * are the whole datagram's length, in the reply too.
 *
 * Include after sha256.inc and lighting_wire.h (for hmac_sha256, light_put64, light_u64,
 * light_equal). No game or OS dependencies.
 *
 * The message set below is a DRAFT for the first vertical slice and will be finalised together
 * with native/internal/game/eliminator.go. Everything named EL_*_DRAFT is open to change.
 */
#ifndef FH2MP_ELIMINATOR_WIRE_H
#define FH2MP_ELIMINATOR_WIRE_H

#define EL_BASE 58u          /* fixed payload bytes before the records (and the trailing MAC) */
#define EL_MAC 32u
#define EL_REQUEST (EL_BASE + EL_MAC)

/* Fixed header: side header + magic. */
static const unsigned char el_header[19] = {255,255,254,255,0,0,0,0,0,0,0,'F','H','2','M','P','E','L','1'};

/* Reply only, straight after the base: 28 bytes about the asking player, mirrored by the server (elimYou, Eliminator.snapshot):
 * 0 car class tier, 1 who challenged them (owner id, 0 none), 2 head-to-head opponent, 3 health 0..63, 4 why out (EL_OUT_*),
 * 5 race kind (EL_RACE_*), 6-7 own and 8-9 the nearest rival's distance to the destination (metres, 0xffff unknown), 10-11 seconds
 * left in the race, 12-13 seconds to the phase's next step (the drop, the next shrink; 0xffff none), 14-15 metres outside the area
 * (signed, negative inside, -32768 unknown), 16 place, 17 the winner's owner id, 18-19 reserved, 20-23 and 24-27 the destination's
 * x and z (float32, world metres). */
#define EL_YOU 28u

/* Wire record for one car drop in the reply. Mirrored by the server. */
#define EL_DROP_MAX 24u
#define EL_RECORD 12u
#define EL_LIMIT (EL_BASE + EL_YOU + EL_RECORD * EL_DROP_MAX + EL_MAC)

/* Phases (reply byte 53). Matches EliminatorPhase in native/internal/game/eliminator.go. */
#define EL_PHASE_NONE 0u
#define EL_PHASE_WAITING 1u
#define EL_PHASE_DROPPING 2u
#define EL_PHASE_ACTIVE 3u
#define EL_PHASE_FINAL 4u      /* the final race: everybody still in races to one destination */
#define EL_PHASE_FINISHED 5u

/* Commands (request byte 53). Matches EliminatorCmd in native/internal/game/eliminator.go. */
#define EL_CMD_JOIN 1u
#define EL_CMD_LEAVE 2u
#define EL_CMD_READY 3u
#define EL_CMD_CHALLENGE 4u   /* arg0 = target owner id (1..254), 0 = the nearest player still in */
#define EL_CMD_ACCEPT 5u      /* arg0 = challenger owner id, 0 = whoever challenged this player */
#define EL_CMD_DECLINE 6u     /* arg0 = challenger owner id, 0 = whoever challenged this player */
#define EL_CMD_DROP_CLAIM 7u  /* arg0 = drop id */

/* Reply flags (reply byte 56). */
#define EL_FLAG_AREA_SHRINKING 1u
#define EL_FLAG_ELIMINATED 2u  /* the asking player is out */
#define EL_FLAG_JOINED 4u      /* the asking player is in the mode */
#define EL_FLAG_OUTSIDE 8u     /* the asking player's car is outside the area and losing health */
#define EL_FLAG_REACH 16u      /* another car still in and not racing is within challenge reach: a challenge would find it */

/* Why a player is out ("you" byte 4): FH4's elimination reasons in FH4's order from 1 (4, FH4's debug reason, unused). */
#define EL_OUT_NONE 0u
#define EL_OUT_NO_HEALTH 1u
#define EL_OUT_LOST_HEAD_TO_HEAD 2u
#define EL_OUT_ABORTED_HEAD_TO_HEAD 3u
#define EL_OUT_LOST_FINAL_RACE 5u
#define EL_OUT_HEAD_TO_HEAD_TIMEOUT 6u

/* Race kinds ("you" byte 5). */
#define EL_RACE_NONE 0u
#define EL_RACE_HEAD_TO_HEAD 1u
#define EL_RACE_FINAL 2u

typedef struct { unsigned char id, cls; float x, z; } el_drop;   /* id 1.., cls = car class tier, x/z = world metres */

/* One reply, unpacked: the match (phase, players still in, shrinks done, EL_FLAG_* about the asking player), the asking player's block
 * and the drops. Distances and seconds are 0xffff when unknown or none; edge is metres outside the area, negative inside, -32768 unknown. */
typedef struct {
    unsigned char phase, players, area, flags;
    unsigned char tier, challenger, opponent, health, out, race, place, winner;
    unsigned short mine_m, rival_m, race_s, next_s;
    short edge_m;
    float dest_x, dest_z;
    unsigned count;
    el_drop drops[EL_DROP_MAX];
} el_state;

static unsigned short el_u16(const unsigned char *p) { return (unsigned short)(p[0] | p[1] << 8); }
static float el_f32(const unsigned char *p) { float f; unsigned char *d = (unsigned char *)&f; unsigned b; for (b = 0; b < 4; b++) d[b] = p[b]; return f; }

static int el_finite(float f) { return f == f && f - f == 0.0f; }

/* Builds the request: header, type 1, xuid, seq, epoch, car, cmd, arg0/arg1, then the MAC. */
static void el_request(unsigned char out[EL_REQUEST], const unsigned char key[32],
                       unsigned long long xuid, unsigned long long seq, const unsigned char epoch[16],
                       unsigned char car, unsigned char cmd, unsigned arg0, unsigned arg1)
{
    unsigned i;
    for (i = 0; i < 19; i++) out[i] = el_header[i];
    out[9] = EL_REQUEST; out[10] = 0; out[19] = 1;
    light_put64(out + 20, xuid); light_put64(out + 28, seq);
    for (i = 0; i < 16; i++) out[36 + i] = epoch[i];
    out[52] = car; out[53] = cmd;
    out[54] = (unsigned char)(arg0 & 0xff); out[55] = (unsigned char)((arg0 >> 8) & 0xff);
    out[56] = (unsigned char)(arg1 & 0xff); out[57] = 0;
    hmac_sha256(key, 32, out, EL_BASE, out + EL_BASE);
}

/* Validates a reply (same rules as light_response/honk_response: this player's xuid and epoch, a
 * sequence that is new and recent, the signature) and unpacks it into *st; returns 1, or 0 for anything else (*st is then
 * partly written and must not be used). */
static int el_response(const unsigned char *data, unsigned n, const unsigned char key[32],
                       unsigned long long xuid, unsigned long long sent, unsigned long long received,
                       const unsigned char epoch[16], el_state *st)
{
    unsigned i, j, c; unsigned char mac[32]; unsigned long long seq;
    if (n < EL_BASE + EL_YOU + EL_MAC || n > EL_LIMIT || !light_equal(data, el_header, 9) || !light_equal(data + 11, el_header + 11, 8) ||
        (unsigned)(data[9] | data[10] << 8) != n || data[19] != 2 || light_u64(data + 20) != xuid ||
        !light_equal(data + 36, epoch, 16) || data[52] > 127) return 0;
    seq = light_u64(data + 28); c = data[57];
    if (seq <= received || seq > sent || sent - seq > 20 || c > EL_DROP_MAX || n != EL_BASE + EL_YOU + EL_RECORD * c + EL_MAC) return 0;
    hmac_sha256(key, 32, data, n - EL_MAC, mac);
    if (!light_equal(mac, data + n - EL_MAC, EL_MAC)) return 0;
    { const unsigned char *y = data + EL_BASE;
      st->phase = data[53]; st->players = data[54]; st->area = data[55]; st->flags = data[56];
      st->tier = y[0]; st->challenger = y[1]; st->opponent = y[2]; st->health = y[3]; st->out = y[4]; st->race = y[5];
      st->mine_m = el_u16(y + 6); st->rival_m = el_u16(y + 8); st->race_s = el_u16(y + 10); st->next_s = el_u16(y + 12);
      st->edge_m = (short)el_u16(y + 14); st->place = y[16]; st->winner = y[17];
      st->dest_x = el_f32(y + 20); st->dest_z = el_f32(y + 24);
      if (st->health > 63 || st->race > EL_RACE_FINAL || !el_finite(st->dest_x) || !el_finite(st->dest_z)) return 0; }
    for (i = 0; i < c; i++) {
        const unsigned char *r = data + EL_BASE + EL_YOU + EL_RECORD * i; el_drop *o = st->drops + i; unsigned k;
        o->id = r[0]; o->cls = r[1];
        for (k = 0; k < 2; k++) {
            unsigned char *dst = (unsigned char *)&o->x + 4 * k; unsigned b;
            for (b = 0; b < 4; b++) dst[b] = r[2 + 4 * k + b];
            if (!el_finite(k ? o->z : o->x)) return 0;
        }
        if (!o->id || o->id == 255) return 0;
        for (j = 0; j < i; j++) if (st->drops[j].id == o->id) return 0;
    }
    st->count = c;
    return 1;
}

#endif
