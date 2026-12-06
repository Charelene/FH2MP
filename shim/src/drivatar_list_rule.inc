/* The pure decision of drivatar_list_guard.inc (tested natively by tests/test_drivatar_list_guard.sh). */
#define DLG_RECORD 0x2658ull           /* one record of DrivatarDataManager's Drivatar vector */

/* -> 1 when record `index` of the vector [begin, end) is there to read. An empty vector is begin == end, and begin is NULL until it first holds one. */
static int dlg_has_record(unsigned long long begin, unsigned long long end, unsigned index)
{
    return begin != 0 && end > begin && (end - begin) / DLG_RECORD > index;
}

/* rax for the game's `test al,al`: AL cleared when the record is not there, so its `je` skips that profile; the rest of rax as it was */
static unsigned long long dlg_rax(unsigned long long rax, int has_record)
{
    return has_record ? rax : rax & ~0xffull;
}
