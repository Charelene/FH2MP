/* The pure decision of state_machine_guard.inc (tested natively by tests/test_state_machine.sh). */

#define SM_ZF 0x40ull
#define SM_SF 0x80ull
#define SM_OF 0x800ull

/* The second site: the instance update's call of the count getter (game+0x16fa0ff: mov rcx,r15 ; call rel32) and the getter itself. */
#define SM_COUNT_CALL 0x16fa102u
#define SM_COUNT_FN 0x170e8d0u
static const unsigned char g_sm_count_call[8] = {0x49, 0x8b, 0xcf, 0xe8, 0xc9, 0x47, 0x01, 0x00};
static const unsigned char g_sm_count_fn[8] = {0x48, 0x8b, 0x41, 0x24, 0x8b, 0x40, 0x20, 0xc3}; /* mov rax,[rcx+0x24] ; mov eax,[rax+0x20] ; ret */

/* The rva a call rel32 at `site` (its e8 byte at code[0]) goes to. */
static inline unsigned sm_call_target(unsigned site, const unsigned char *code)
{
    int rel = (int)((unsigned)code[1] | (unsigned)code[2] << 8 | (unsigned)code[3] << 16 | (unsigned)code[4] << 24);
    return site + 5u + (unsigned)rel;
}

/* At the jle after the node count test: 1 when the game would walk the node list (the jle is not taken: ZF clear and SF equal to OF) and
 * the list is NULL: the walk's first read would be of address 0. */
static int sm_skip(unsigned long long rflags, unsigned long long list)
{
    int taken = (rflags & SM_ZF) != 0 || ((rflags & SM_SF) != 0) != ((rflags & SM_OF) != 0);
    return !taken && list == 0;
}
