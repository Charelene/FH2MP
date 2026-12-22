#!/usr/bin/env bash
# The text control guard (src/ui_text_guard.inc, issue #369): what it leaves in a control that is given no text object, natively, on a stand-in of the
# game's control and of the text object it held before.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/t.c" <<'EOT'
#include <stdio.h>
#include <string.h>
#define UI_TEXT_GUARD_LOGIC_ONLY
#include "ui_text_guard.inc"
static int failed;
#define CHECK(cond) do { if (!(cond)) { printf("FAIL line %d: %s\n", __LINE__, #cond); failed++; } } while (0)

static int released;
static void *released_object, *seen_in_control;
static unsigned char control[0x80];
static void release(void *object) { released++; released_object = object; seen_in_control = *(void **)(control + 0x40); }

int main(void)
{
    void *vtable[8] = {0};
    struct { void **vtable; int refs; } old = {vtable, 1};
    unsigned char before[0x80];
    int i;
    vtable[0x18 / 8] = (void *)release;

    memset(control, 0xcc, sizeof control);
    memcpy(before, control, sizeof before);
    *(void **)(control + 0x40) = &old;
    utg_clear(control);
    CHECK(released == 1 && released_object == &old);                    /* the text it held is given back once ... */
    CHECK(seen_in_control == NULL);                                     /* ... after the control let go of it, as the game does */
    CHECK(*(void **)(control + 0x40) == NULL);
    CHECK(*(int *)(control + 0x34) == 1 && *(int *)(control + 0x30) == 0);
    CHECK(*(const unsigned short **)(control + 0x28) != NULL && **(const unsigned short **)(control + 0x28) == 0);   /* an empty text, never NULL */
    for (i = 0; i < (int)sizeof control; i++) {
        if (i < 0x28 || i >= 0x48 || (i >= 0x38 && i < 0x40)) CHECK(control[i] == before[i]);   /* nothing else is touched */
    }

    utg_clear(control);                                                 /* a control without a text before: nothing to give back */
    CHECK(released == 1 && *(void **)(control + 0x40) == NULL);

    if (!failed) puts("ui text guard: all checks pass");
    return failed != 0;
}
EOT
${HOSTCC:-cc} -O2 -Wall -Wextra -Wno-unused-function -I src -o "$tmp/t" "$tmp/t.c"
"$tmp/t"
