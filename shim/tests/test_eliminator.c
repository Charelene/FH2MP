/* Isolated test of src/eliminator_wire.h (the FH2MPEL1 side channel): the request the C code builds and the reply it accepts, against the frozen
 * vectors the server's own test also reads (native/internal/game/eliminator_test.go, TestEliminatorWireVectors). No game, no network. */
#include <assert.h>
#include <stdio.h>
#include <string.h>
#include "src/sha256.inc"
#include "src/lighting_wire.h"
#include "src/eliminator_wire.h"

static unsigned char g_key[32];
static const unsigned char g_epoch[16] = {0xa0,0xa1,0xa2,0xa3,0xa4,0xa5,0xa6,0xa7,0xa8,0xa9,0xaa,0xab,0xac,0xad,0xae,0xaf};
#define XUID 0x0102030405060708ull
#define SEQ 5ull

static int hex_value(int c) {return c>='a' ? c-'a'+10 : c>='A' ? c-'A'+10 : c-'0';}
static unsigned read_hex(const char *path,unsigned char *out,unsigned max)
{
    FILE *f=fopen(path,"r"); char line[2048]; unsigned n=0,i;
    assert(f && fgets(line,sizeof line,f)); fclose(f);
    for(i=0;line[i] && line[i+1] && line[i]!='\n' && line[i]!='\r' && n<max;i+=2) out[n++]=(unsigned char)(hex_value(line[i])*16+hex_value(line[i+1]));
    return n;
}
static void resign(unsigned char *data,unsigned n) {hmac_sha256(g_key,32,data,n-EL_MAC,data+n-EL_MAC);}

/* el_response with this test's key, xuid and epoch; sent = received + 1 = SEQ unless given. */
static int accepts(const unsigned char *data,unsigned n,unsigned long long sent,unsigned long long received,el_state *st)
{
    return el_response(data,n,g_key,XUID,sent,received,g_epoch,st);
}

int main(int argc,char **argv)
{
    unsigned char request[EL_REQUEST],reply[EL_LIMIT],bad[EL_LIMIT]; el_state st; unsigned i,n;
    for(i=0;i<32;i++) g_key[i]=(unsigned char)i;
    el_request(request,g_key,XUID,SEQ,g_epoch,3,EL_CMD_DROP_CLAIM,7,0);
    if(argc==2 && !strcmp(argv[1],"--vector")) {
        for(i=0;i<EL_REQUEST;i++) printf("%02x",request[i]);
        printf("\n");
        return 0;
    }
    assert(argc==3 && !strcmp(argv[1],"--reply"));
    n=read_hex(argv[2],reply,sizeof reply);

    /* the server's reply (TestEliminatorWireVectors): active, 2 players, 2 shrinks done, shrinking + joined; tier 3 (A), health 40, racing
     * owner 2 head-to-head to (1500.5, -2200.25): 900 m to go, the rival 950 m, 95 s left, the next shrink in 30 s; two drops */
    assert(accepts(reply,n,SEQ,SEQ-1,&st));
    assert(st.phase==EL_PHASE_ACTIVE && st.players==2 && st.area==2 && st.flags==(EL_FLAG_AREA_SHRINKING|EL_FLAG_JOINED));
    assert(st.tier==3 && st.challenger==0 && st.opponent==2 && st.health==40 && st.out==EL_OUT_NONE && st.race==EL_RACE_HEAD_TO_HEAD);
    assert(st.mine_m==900 && st.rival_m==950 && st.race_s==95 && st.next_s==30 && st.place==0 && st.winner==0);
    assert(st.dest_x==1500.5f && st.dest_z==-2200.25f);
    assert(st.count==2 && st.drops[0].id==1 && st.drops[0].cls==4 && st.drops[0].x==100.5f && st.drops[0].z==-200.25f);
    assert(st.drops[1].id==2 && st.drops[1].cls==0 && st.drops[1].x==-1.0f && st.drops[1].z==2.0f);

    /* refused: the request's length field in a longer reply (the fault this test is for), an answer already taken, one to a request not sent yet,
     * one cut short, a wrong signature, a request sent back */
    memcpy(bad,reply,n); bad[9]=EL_REQUEST; resign(bad,n);
    assert(!accepts(bad,n,SEQ,SEQ-1,&st));
    assert(!accepts(reply,n,SEQ,SEQ,&st));
    assert(!accepts(reply,n,SEQ-1,SEQ-2,&st));
    assert(!accepts(reply,n-1,SEQ,SEQ-1,&st));
    memcpy(bad,reply,n); bad[n-1]^=1;
    assert(!accepts(bad,n,SEQ,SEQ-1,&st));
    assert(!accepts(request,EL_REQUEST,SEQ,SEQ-1,&st));
    /* and a block whose health is past 63 */
    memcpy(bad,reply,n); bad[EL_BASE+3]=64; resign(bad,n);
    assert(!accepts(bad,n,SEQ,SEQ-1,&st));
    printf("eliminator wire: ok\n");
    return 0;
}
