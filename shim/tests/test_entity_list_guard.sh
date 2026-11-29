#!/usr/bin/env bash
# The entity list guard (src/entity_list_guard.inc, issue #589): the list head it hands the game's walk at game+0x551827 (src/entity_list_rule.inc),
# natively, against a stand-in of the game's own code there (mov rdi,[rax] ; cmp rdi,rax ; je <empty-list exit>). With a NULL head the game read
# address 0; with the guard's head the walk takes its empty-list exit, and a real list is walked as before.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/t.c" <<'EOT'
#include <stdint.h>
#include <stdio.h>
#include "entity_list_rule.inc"
static int failed;
#define CHECK(cond) do { if (!(cond)) { printf("FAIL line %d: %s\n", __LINE__, #cond); failed++; } } while (0)

/* game+0x551827..0x5518f5 as far as the guard matters: how many entries the walk visits before its exit (the std::function call per entry). */
static int walk(unsigned long long rax)
{
    const elg_node *head = (const elg_node *)(uintptr_t)rax, *n = head->next;   /* mov rdi,[rax] */
    int visited = 0;
    while (n != head) {                                                        /* cmp rdi,rax ; je exit ... cmp rdi,[r12] ; jne loop */
        visited++;
        n = n->next;
    }
    return visited;
}

int main(void)
{
    static elg_node empty = {&empty, &empty};
    elg_node head, a, b;
    head.next = &a; a.next = &b; b.next = &head;
    head.prev = &b; a.prev = &head; b.prev = &a;

    CHECK(elg_head(0, &empty) == (unsigned long long)(uintptr_t)&empty);          /* the crash case: our empty head */
    CHECK(walk(elg_head(0, &empty)) == 0);                                        /* ... which the game's walk exits at once */
    CHECK(empty.next == &empty && empty.prev == &empty);                          /* and that leaves it as it was */
    CHECK(elg_head((unsigned long long)(uintptr_t)&head, &empty) == (unsigned long long)(uintptr_t)&head);   /* a real list: untouched */
    CHECK(walk(elg_head((unsigned long long)(uintptr_t)&head, &empty)) == 2);
    {
        static elg_node own = {&own, &own};                                       /* the game's own empty list: untouched, empty */
        CHECK(walk(elg_head((unsigned long long)(uintptr_t)&own, &empty)) == 0);
    }

    if (!failed) puts("entity list guard: all checks pass");
    return failed != 0;
}
EOT
${HOSTCC:-cc} -O2 -Wall -Wextra -I src -o "$tmp/t" "$tmp/t.c"
"$tmp/t"
