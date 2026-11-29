/* The pure decision of entity_list_guard.inc (tested natively by tests/test_entity_list_guard.sh). */

/* An MSVC std::list head node: _Next, _Prev. An empty list's head points at itself. */
typedef struct elg_node {
    struct elg_node *next, *prev;
} elg_node;

/* The list head the walk at game+0x551827 reads (rax = the list's _Myhead): the list's own, or `empty` (a head whose _Next is itself) when the
 * list has none, so the game's own "next == head" test takes its empty-list exit. */
static unsigned long long elg_head(unsigned long long rax, const elg_node *empty)
{
    return rax ? rax : (unsigned long long)(uintptr_t)empty;
}
