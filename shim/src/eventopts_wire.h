/* FH2MP event options v1 (native/internal/game/eventopts.go). Include after sha256.inc and lighting_wire.h; no game or OS dependencies.
 * Request (client -> server) and reply (server -> client) are the same 90 bytes: header 19 (magic FH2MPEO1), type u8 @19 (1 request, 2 reply),
 * xuid u64 @20, seq u64 @28, ticket epoch 16 @36, byte @52 (request: what this game's Modded cars row is set to, 0 Not allowed, 1 Allowed, while
 * its player has Event Options open and for a few seconds after that player started the event, 255 the rest of the time; reply: bit 0 = the
 * session's pending or running event takes modded cars, bit 1 = another player of the session has the row on Allowed right now), byte @53
 * (request: what this game's Game Type row is set to, 0 Normal Race, 1 Last Man Standing, said on the same terms as byte 52; 255 nothing to say,
 * and what a shim without the row, or a screen without it, sends as 0 or 255; reply: 0), reserved u32 @54 = 0, HMAC-SHA256 under the ticket key
 * over the first 58 bytes. State, not events: a lost datagram heals on the next. A server from before the Game Type byte refuses a request
 * whose byte 53 is not 0, so the server goes out before a shim that can say 1. */
#ifndef FH2MP_EVENTOPTS_WIRE_H
#define FH2MP_EVENTOPTS_WIRE_H
#define EO_BASE 58u
#define EO_MAC 32u
#define EO_REQUEST (EO_BASE + EO_MAC)
#define EO_NONE 255u
#define EO_MODDED 1u
#define EO_COMING 2u
static const unsigned char eo_header[19] = {255,255,254,255,0,0,0,0,0,0,0,'F','H','2','M','P','E','O','1'};
static void eo_request(unsigned char out[EO_REQUEST], const unsigned char key[32], unsigned long long xuid, unsigned long long seq,
                       const unsigned char epoch[16], unsigned char choice, unsigned char mode)
{
    unsigned i;
    for(i=0;i<19;i++) out[i]=eo_header[i];
    out[9]=EO_REQUEST; out[10]=0; out[19]=1;
    light_put64(out+20,xuid); light_put64(out+28,seq);
    for(i=0;i<16;i++) out[36+i]=epoch[i];
    out[52]=choice<=1 ? choice : EO_NONE;
    out[53]=mode<=1 ? mode : EO_NONE;
    for(i=54;i<EO_BASE;i++) out[i]=0;
    hmac_sha256(key,32,out,EO_BASE,out+EO_BASE);
}
/* Checks a reply (this player's xuid and epoch, a sequence number that is new and recent, the signature); returns 1 with *flags (EO_MODDED
 * and EO_COMING), or 0 for anything else. */
static int eo_response(const unsigned char *data, unsigned n, const unsigned char key[32], unsigned long long xuid, unsigned long long sent,
                       unsigned long long received, const unsigned char epoch[16], unsigned char *flags)
{
    unsigned char mac[32]; unsigned long long seq;
    if(n!=EO_REQUEST || !light_equal(data,eo_header,9) || !light_equal(data+11,eo_header+11,8) ||
       (unsigned)(data[9] | data[10]<<8)!=n || data[19]!=2 || light_u64(data+20)!=xuid || !light_equal(data+36,epoch,16) ||
       data[52]>(EO_MODDED|EO_COMING) || data[53] || data[54] || data[55] || data[56] || data[57]) return 0;
    seq=light_u64(data+28);
    if(seq<=received || seq>sent || sent-seq>40) return 0;
    hmac_sha256(key,32,data,n-EO_MAC,mac);
    if(!light_equal(mac,data+n-EO_MAC,EO_MAC)) return 0;
    *flags=data[52];
    return 1;
}
/* A pop-up (type 3, native/internal/game/lmtoast.go): the server's second datagram after a reply while the world runs Last Man Standing. id u32 @52, kind u8 @56
 * (0 info, 1 warning, 2 out, 3 winner), icon u8 @57, title length @58, subtitle length @59, title 28 bytes @60, subtitle 45 bytes @88, signature at 136. The server
 * repeats a pop-up for a few seconds; the caller shows each id once. */
#define LMP_BASE 136u
#define LMP_SIZE (LMP_BASE + EO_MAC)
#define LMP_TITLE 28u
#define LMP_SUB 45u
typedef struct { unsigned id; unsigned char kind, icon; char title[LMP_TITLE + 1]; char sub[LMP_SUB + 1]; } lmp_t;
static int lmp_parse(const unsigned char *data, unsigned n, const unsigned char key[32], unsigned long long xuid, unsigned long long sent,
                          const unsigned char epoch[16], lmp_t *out)
{
    unsigned char mac[32]; unsigned long long seq; unsigned tl, sl, i;
    if(n!=LMP_SIZE || !light_equal(data,eo_header,9) || !light_equal(data+11,eo_header+11,8) || (unsigned)(data[9] | data[10]<<8)!=n ||
       data[19]!=3 || light_u64(data+20)!=xuid || !light_equal(data+36,epoch,16)) return 0;
    seq=light_u64(data+28);
    if(seq>sent || sent-seq>40) return 0;
    tl=data[58]; sl=data[59];
    if(tl==0 || tl>LMP_TITLE || sl>LMP_SUB || data[56]>3 || data[57]>9) return 0;
    hmac_sha256(key,32,data,LMP_BASE,mac);
    if(!light_equal(mac,data+LMP_BASE,EO_MAC)) return 0;
    out->id=(unsigned)data[52] | (unsigned)data[53]<<8 | (unsigned)data[54]<<16 | (unsigned)data[55]<<24;
    out->kind=data[56]; out->icon=data[57];
    for(i=0;i<tl;i++) out->title[i]=(char)data[60+i];
    out->title[tl]=0;
    for(i=0;i<sl;i++) out->sub[i]=(char)data[88+i];
    out->sub[sl]=0;
    return 1;
}
/* The state (type 4, native/internal/game/lmtoast.go): the same 90 bytes as a reply, sent after each reply while the world runs Last Man Standing.
 * phase u8 @52 (1 warmup lap, 2 elimination cycle, 3 final of two, 4 over), flags u8 @53 (bit 0 this player is out, bit 1 this player is last and
 * about to be), place u8 @54 (this player's place among the racers still in, or the finishing place of one that is out), in u8 @55 (racers
 * still in), tenths u16 @56 (tenths of a second to the next elimination, 0 outside the cycle), signature at 58. A reply and a state are the same
 * length: the type byte tells them apart. */
typedef struct { unsigned char phase, flags, place, in; unsigned tenths; } lms_state_t;
static int lms_state_parse(const unsigned char *data, unsigned n, const unsigned char key[32], unsigned long long xuid, unsigned long long sent,
                           const unsigned char epoch[16], lms_state_t *out)
{
    unsigned char mac[32]; unsigned long long seq;
    if(n!=EO_REQUEST || !light_equal(data,eo_header,9) || !light_equal(data+11,eo_header+11,8) || (unsigned)(data[9] | data[10]<<8)!=n ||
       data[19]!=4 || light_u64(data+20)!=xuid || !light_equal(data+36,epoch,16)) return 0;
    seq=light_u64(data+28);
    if(seq>sent || sent-seq>40) return 0;
    out->tenths=(unsigned)data[56] | (unsigned)data[57]<<8;
    if(data[52]<1 || data[52]>4 || data[53]>3 || out->tenths>3000) return 0;
    hmac_sha256(key,32,data,EO_BASE,mac);
    if(!light_equal(mac,data+EO_BASE,EO_MAC)) return 0;
    out->phase=data[52]; out->flags=data[53]; out->place=data[54]; out->in=data[55];
    return 1;
}
#endif
