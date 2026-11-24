/* Isolated tests of the Modded cars event option: src/event_options.inc (the row on the Event Options screen, with stand-ins for the game's
 * functions), src/eventopts_wire.h (the datagrams, against the vectors the server's tests froze) and the state of src/eventopts_sync.inc (what is
 * said to the server and when, what a reply and its absence do). Checked: the row is made the way the game's builder makes its own (title, two
 * choices, a function the game can call), it goes into the page's collection after the game's rows, every object the row code made is given
 * back exactly once, the leader's choice is said for a few seconds after the game calls the row's function, and nothing is added outside a
 * session, against a server that does not answer, or on a page without a collection; the row's setting is said while the screen is open and
 * a change of our row (and only ours) is noticed; an invite toast gets its wrench exactly when the server's newest answer says so. The game is
 * never loaded, no network call is made.
 *   test.exe <request vector> <reply vector, event not modded> <reply vector, event modded> <reply vector, one may be coming> */
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static char g_log[16384];
static int read_game_memory(const void *p, void *out, SIZE_T n) { if ((UINT_PTR)p < 0x10000) return 0; memcpy(out, p, n); return 1; }
static void log_begin(void) { strcat(g_log, "|"); }
static void log_raw(const char *s) { strcat(g_log, s); }
static void log_dec(unsigned long v) { char b[24]; sprintf(b, "%lu", v); strcat(g_log, b); }
#include "src/sha256.inc"
#include "src/lighting_wire.h"
static volatile LONG g_ppi_modded_ok;   /* picker_pi.inc's */
static volatile LONG g_rt_layout = 1;   /* race_toast.inc's: the toast's layout is in place */
static ULONGLONG g_now = 100000;
#define EVO_NOW() g_now
#define EVO_TEST
#include "src/eventopts_sync.inc"
#include "src/event_options.inc"

static int failed;
#define CHECK(cond) do { if (!(cond)) { printf("FAIL line %d: %s\n", __LINE__, #cond); failed++; } } while (0)

/* ---- a stand-in game: counted objects (the count at +0x10) and display strings released through their vftable ---- */
/* the first 0xa8 bytes are the game's (a choice list's five vftables, a row's SelectedIndex and function go in there); the stand-in's own
 * fields come after */
struct object { void *vtable; void *pad; LONG count; int kind; unsigned char game[0x90]; char text[32]; int value; void *parts[8]; int n; int selected; struct evo_fn fn; };
enum { K_LIST = 1, K_ENTRY, K_TEXT, K_ROW };
static int g_live_objects, g_live_strings, g_freed, g_in_session = 1, g_alloc_fails;
static struct object *g_rows[8];
static int g_row_count;
static char g_type_token, g_list_vt[5], g_fn_vt;

struct dstring { void **vtable; int count; char text[32]; };
static void ds_addref(void *s) { ((struct dstring *)s)->count++; }
static void ds_release(void *s) { if (--((struct dstring *)s)->count == 0) { g_live_strings--; free(s); } }
static void *g_ds_vtable[4] = {NULL, NULL, (void *)ds_addref, (void *)ds_release};

static struct object *new_object(int kind)
{
    struct object *o = calloc(1, sizeof *o);
    o->count = 1;
    o->kind = kind;
    g_live_objects++;
    return o;
}

static void **fake_make_string(void **out, const char *text, int length)
{
    struct dstring *s = calloc(1, sizeof *s);
    CHECK(length == -1);
    s->vtable = g_ds_vtable;
    s->count = 1;
    strcpy(s->text, text);
    g_live_strings++;
    *out = s;
    return out;
}

static void **fake_text_from(void **out, void **display)
{
    struct object *o = new_object(K_TEXT);
    strcpy(o->text, ((struct dstring *)*display)->text);
    *out = o;
    return out;
}

static void fake_free(void *object)
{
    struct object *o = object;
    int i;
    CHECK(o->count == 0);
    for (i = 0; i < o->n; i++) {   /* a list gives back its entries, a row its title and its choices, as the game's do */
        struct object *p = o->parts[i];
        if (InterlockedDecrement(&p->count) == 0) fake_free(p);
    }
    g_live_objects--;
    g_freed++;
    free(o);
}

static void *fake_list_type(void) { return &g_type_token; }

static void *fake_alloc(unsigned long long size, void *type)
{
    CHECK(size == 0x58 && type == &g_type_token);
    return g_alloc_fails ? NULL : new_object(K_LIST);
}

static void *fake_list_base(void *list) { return list; }

static void **fake_make_entry(void **out, int *value, void **display)
{
    struct object *o = new_object(K_ENTRY);
    o->value = *value;
    strcpy(o->text, ((struct dstring *)*display)->text);
    *out = o;
    return out;
}

static void fake_insert(void *list, int index, void *entry)
{
    struct object *l = list;
    CHECK(index == l->n && l->n < 8);
    InterlockedIncrement(&((struct object *)entry)->count);
    l->parts[l->n++] = entry;
}

static void **fake_make_row(void **out, void **title, int selected, void **choices, void *function)
{
    struct object *row = new_object(K_ROW);
    struct evo_fn *fn = function;
    CHECK(fn->vtable == &g_fn_vt && fn->impl == fn);   /* the wrapper in the function's own space */
    row->selected = selected;
    row->fn = *fn;
    row->fn.impl = &row->fn;
    *(int *)((unsigned char *)row + EVO_ROW_SELECTED) = selected;
    *(void **)((unsigned char *)row + EVO_ROW_FN_IMPL) = &row->fn;
    fn->impl = NULL;                                   /* the game empties the function it was given */
    InterlockedIncrement(&((struct object *)*title)->count);
    InterlockedIncrement(&((struct object *)*choices)->count);
    row->parts[row->n++] = *title;
    row->parts[row->n++] = *choices;
    *out = row;
    return out;
}

static int fake_add_row(void *collection, void *row)
{
    CHECK(collection == (void *)g_rows);
    InterlockedIncrement(&((struct object *)row)->count);
    g_rows[g_row_count] = row;
    return g_row_count++;
}

static void fake_insert_row(void *collection, int index, void *row)
{
    int i;
    CHECK(collection == (void *)g_rows);
    InterlockedIncrement(&((struct object *)row)->count);
    for (i = g_row_count; i > index; i--) g_rows[i] = g_rows[i - 1];
    g_rows[index] = row;
    g_row_count++;
}

static void *fake_row_at(void *collection, int index)
{
    CHECK(collection == (void *)g_rows && index >= 0 && index < g_row_count);
    return g_rows[index];
}

static int fake_row_count(void *collection)
{
    CHECK(collection == (void *)g_rows);
    return g_row_count;
}

static void fake_remove_row(void *collection, int index)
{
    struct object *row = g_rows[index];
    int i;
    CHECK(collection == (void *)g_rows && index >= 0 && index < g_row_count);
    for (i = index; i < g_row_count - 1; i++) g_rows[i] = g_rows[i + 1];
    g_row_count--;
    evo_release(row);
}

static int evo_in_session(const unsigned char *img) { (void)img; return g_in_session; }
static int g_lmp_shown_test;
static void lmp_show(const lmp_t *t) { (void)t; g_lmp_shown_test++; }

/* the game's setter of a row's SelectedIndex: the int is at +0x28 of the boxed value */
static void *fake_selected(void *property, void *row, void *value)
{
    (void)property;
    *(int *)((unsigned char *)row + EVO_ROW_SELECTED) = *(int *)((unsigned char *)value + 0x28);
    return row;
}
static void set_row(void *row, int index)
{
    unsigned char boxed[0x30] = {0};
    *(int *)(boxed + 0x28) = index;
    CHECK(evo_selected_hook(NULL, row, boxed) == row);
}

/* the game's change notice, and the popup's Text property */
static char g_text_prop;
static int g_notices, g_text_notices;
static void fake_notify(void *object, void *property) { (void)object; g_notices++; if (property == &g_text_prop) g_text_notices++; }
static void *fake_text_property(void) { return &g_text_prop; }

static void *fake_builder(void *page, void *b, void *c, void *d)
{
    (void)b; (void)c; (void)d;
    if (*(void **)((unsigned char *)page + EVO_PAGE_ROWS)) {   /* the game's own rows come first */
        struct object *row = new_object(K_ROW);
        strcpy(row->text, "Car Class");
        g_rows[g_row_count++] = row;
    }
    return (void *)0x1234;
}

static void drop_rows(void)
{
    while (g_row_count) {
        struct object *row = g_rows[--g_row_count];
        if (InterlockedDecrement(&row->count) == 0) fake_free(row);
    }
}

static int hex_value(int c) { return c >= 'a' ? c - 'a' + 10 : c >= 'A' ? c - 'A' + 10 : c - '0'; }
static unsigned read_hex(const char *path, unsigned char *out, unsigned max)
{
    FILE *f = fopen(path, "r");
    char line[1024];
    unsigned n = 0, i;
    if (!f || !fgets(line, sizeof line, f)) { printf("cannot read %s\n", path); exit(2); }
    fclose(f);
    for (i = 0; line[i] && line[i + 1] && line[i] != '\n' && line[i] != '\r' && n < max; i += 2) out[n++] = (unsigned char)(hex_value(line[i]) * 16 + hex_value(line[i + 1]));
    return n;
}

/* the datagrams against the server's frozen vectors (key 0..31, epoch 16..31, xuid 0x9000123456789, sequence number 9, choice Allowed) */
static void wire(char **argv)
{
    unsigned char key[32], epoch[16], want[128], got[EO_REQUEST], reply[128], flags = 9;
    unsigned i, n;
    for (i = 0; i < 32; i++) key[i] = (unsigned char)i;
    for (i = 0; i < 16; i++) epoch[i] = (unsigned char)(16 + i);
    n = read_hex(argv[1], want, sizeof want);
    eo_request(got, key, 0x9000123456789ull, 9, epoch, 1, 0);
    CHECK(n == EO_REQUEST && !memcmp(got, want, EO_REQUEST));
    eo_request(got, key, 0x9000123456789ull, 9, epoch, 7, 0);
    CHECK(got[52] == EO_NONE);                                             /* anything but 0 or 1 is said as "nothing" */
    eo_request(got, key, 0x9000123456789ull, 9, epoch, 0, 1);
    CHECK(got[52] == 0 && got[53] == 1);                                    /* the game type rides in byte 53 */
    eo_request(got, key, 0x9000123456789ull, 9, epoch, 0, 9);
    CHECK(got[53] == EO_NONE);
    n = read_hex(argv[2], reply, sizeof reply);
    CHECK(eo_response(reply, n, key, 0x9000123456789ull, 9, 8, epoch, &flags) && flags == 0);
    n = read_hex(argv[3], reply, sizeof reply);
    CHECK(eo_response(reply, n, key, 0x9000123456789ull, 9, 8, epoch, &flags) && flags == EO_MODDED);
    n = read_hex(argv[4], reply, sizeof reply);
    CHECK(eo_response(reply, n, key, 0x9000123456789ull, 9, 8, epoch, &flags) && flags == EO_COMING);
    CHECK(!eo_response(reply, n, key, 0x9000123456789ull, 9, 9, epoch, &flags));   /* already seen */
    CHECK(!eo_response(reply, n, key, 0x9000123456789ull, 8, 0, epoch, &flags));   /* never asked */
    CHECK(!eo_response(reply, n, key, 0x9000123456788ull, 9, 8, epoch, &flags));   /* another player's */
    CHECK(!eo_response(want, EO_REQUEST, key, 0x9000123456789ull, 9, 8, epoch, &flags));   /* a request is not a reply */
    reply[52] ^= 1;
    CHECK(!eo_response(reply, n, key, 0x9000123456789ull, 9, 8, epoch, &flags));   /* changed on the way */
    reply[52] ^= 1;
    key[0] ^= 1;
    CHECK(!eo_response(reply, n, key, 0x9000123456789ull, 9, 8, epoch, &flags));   /* signed with another key */
}

int main(int argc, char **argv)
{
    static unsigned char page[0x800], bare[0x800];
    struct object *row, *title, *list;
    int i;

    setvbuf(stdout, NULL, _IONBF, 0);
    if (argc < 5) { printf("usage: test.exe <request vector> <reply 0 vector> <reply 1 vector> <reply 2 vector>\n"); return 2; }
    wire(argv);

    g_evo.make_string = fake_make_string;
    g_evo.text_from = fake_text_from;
    g_evo.free_object = fake_free;
    g_evo.list_type = fake_list_type;
    g_evo.alloc = fake_alloc;
    g_evo.list_base = fake_list_base;
    g_evo.make_entry = fake_make_entry;
    g_evo.insert = fake_insert;
    g_evo.make_row = fake_make_row;
    g_evo.add_row = fake_add_row;
    g_evo.insert_row = fake_insert_row;
    g_evo.row_count = fake_row_count;
    g_evo.remove_row = fake_remove_row;
    g_evo.row_at = fake_row_at;
    for (i = 0; i < 5; i++) g_evo.list_vtable[i] = &g_list_vt[i];
    g_evo.fn_vtable = &g_fn_vt;
    g_evo.notify = fake_notify;
    g_evo.text_property = fake_text_property;
    g_evo_selected_orig = fake_selected;
    g_evo_toast_orig = fake_notify;
    g_evo_builder_orig = fake_builder;
    *(void **)(page + EVO_PAGE_ROWS) = g_rows;

    /* a server that has not answered (one without event options, a Road Trip session): the screen is left as the game makes it */
    CHECK(!evo_server_answers());
    evo_builder_hook(page, NULL, NULL, NULL);
    CHECK(g_row_count == 1);
    drop_rows();
    evo_reply(0, g_now);
    CHECK(evo_server_answers() && !g_ppi_modded_ok);

    /* the screen opens in a session whose server answers: the game's row, then ours */
    CHECK(evo_builder_hook(page, NULL, NULL, NULL) == (void *)0x1234);
    CHECK(g_row_count == 2 && !strcmp(g_rows[0]->text, "Car Class"));
    row = g_rows[1];
    title = row->parts[0];
    list = row->parts[1];
    CHECK(row->kind == K_ROW && row->selected == 0 && row->count == 1);                 /* only the collection holds the row */
    CHECK(title->kind == K_TEXT && !strcmp(title->text, "Modded cars") && title->count == 1);
    CHECK(list->kind == K_LIST && list->count == 1 && list->n == 2);
    for (i = 0; i < 5; i++) CHECK(*(void **)((unsigned char *)list + g_evo_list_vtable_at[i]) == &g_list_vt[i]);
    CHECK(((struct object *)list->parts[0])->value == 0 && !strcmp(((struct object *)list->parts[0])->text, "Not allowed"));
    CHECK(((struct object *)list->parts[1])->value == 1 && !strcmp(((struct object *)list->parts[1])->text, "Allowed"));
    CHECK(((struct object *)list->parts[0])->count == 1 && ((struct object *)list->parts[1])->count == 1);
    CHECK(g_live_strings == 0);                                                          /* every display string was released */
    CHECK(strstr(g_log, "the Modded cars row is on it (#1)") != NULL);

    /* the leader starts the event: the game calls the row's function with its SelectedIndex */
    /* while the screen is open the row's setting is said: Not allowed at first, each change of our row at once, nobody else's row */
    CHECK(g_evo_row == row && evo_choice_to_say(g_now) == 0);
    InterlockedExchange(&g_evo_send_now, 0);
    set_row(g_rows[0], 1);                                                              /* the game's own row */
    CHECK(evo_choice_to_say(g_now) == 0 && !g_evo_send_now);
    set_row(row, 1);
    CHECK(evo_choice_to_say(g_now) == 1 && g_evo_send_now);
    InterlockedExchange(&g_evo_send_now, 0);
    set_row(row, 1);                                                                    /* no change: nothing new to say */
    CHECK(!g_evo_send_now);
    CHECK(evo_choice_to_say(g_now + EVO_OPEN_MS) == 1 && evo_choice_to_say(g_now + EVO_OPEN_MS + 1) == EO_NONE);   /* the screen cannot be open for ever */
    set_row(row, 0);
    CHECK(evo_choice_to_say(g_now) == 0);

    /* the leader starts the event: the choice is final, the row is no longer watched */
    row->fn.fn(NULL, 1);
    CHECK(g_evo_row == NULL);
    set_row(row, 0);
    CHECK(evo_choice_to_say(g_now) == 1 && strstr(g_log, "Modded cars allowed (#1)") != NULL);
    CHECK(evo_choice_to_say(g_now + EVO_SAY_MS) == 1 && evo_choice_to_say(g_now + EVO_SAY_MS + 1) == EO_NONE);   /* said for a while, then no more */
    row->fn.fn(NULL, 0);
    CHECK(evo_choice_to_say(g_now) == 0 && strstr(g_log, "Modded cars not allowed (#2)") != NULL);

    /* the server's answers: the car pickers follow the newest one, and an answer that has gone stale counts for nothing */
    evo_reply(EO_MODDED, g_now);
    CHECK(g_ppi_modded_ok && evo_server_answers());
    evo_expire(g_now + EVO_STALE_MS);
    CHECK(g_ppi_modded_ok);
    g_now += EVO_STALE_MS + 1;
    evo_expire(g_now);
    CHECK(!g_ppi_modded_ok && !evo_server_answers());
    evo_reply(0, g_now);

    /* an invite toast: the wrench's switch (the popup's Text) is only set when the newest answer says modded cars, now or coming */
    {
        static unsigned char popup[0x200];
        struct object *empty = new_object(K_TEXT), *text;
        *(void **)(popup + EVO_TOAST_TEXT) = empty;
        g_notices = g_text_notices = 0;
        evo_toast_hook(popup, NULL);
        CHECK(g_notices == 1 && *(void **)(popup + EVO_TOAST_TEXT) == empty);          /* the game's notice ran, Text is as the game left it */
        evo_reply(EO_COMING, g_now);                                                    /* a player has the row on Allowed right now */
        CHECK(!g_ppi_modded_ok);                                                        /* which lets no car in yet */
        g_rt_layout = 0;
        evo_toast_hook(popup, NULL);
        CHECK(*(void **)(popup + EVO_TOAST_TEXT) == empty);                            /* without the layout there is no wrench to switch */
        g_rt_layout = 1;
        evo_toast_hook(popup, NULL);
        text = *(void **)(popup + EVO_TOAST_TEXT);
        CHECK(text != empty && text->kind == K_TEXT && !strcmp(text->text, " ") && text->count == 1 && g_text_notices == 1);
        CHECK(strstr(g_log, "an invite toast shows the wrench") != NULL);
        evo_reply(EO_MODDED, g_now);
        evo_toast_hook(popup, NULL);
        CHECK(*(void **)(popup + EVO_TOAST_TEXT) != text && g_text_notices == 2);      /* the old Text was given back */
        evo_release(*(void **)(popup + EVO_TOAST_TEXT));
        evo_reply(0, g_now);
        CHECK(g_live_strings == 0);
    }

    /* the screen closes: the game drops its rows, and nothing of ours is left behind */
    drop_rows();
    CHECK(g_live_objects == 0 && g_live_strings == 0);

    /* outside a session the game's rows are left as they are */
    g_in_session = 0;
    evo_builder_hook(page, NULL, NULL, NULL);
    CHECK(g_row_count == 1);
    drop_rows();
    g_in_session = 1;

    /* a page without a row collection, and an allocation that gives nothing: the game's code still runs, nothing is added, nothing leaks */
    CHECK(evo_builder_hook(bare, NULL, NULL, NULL) == (void *)0x1234 && g_row_count == 0);
    CHECK(strstr(g_log, "no row collection") != NULL);
    g_alloc_fails = 1;
    evo_builder_hook(page, NULL, NULL, NULL);
    CHECK(g_row_count == 1);
    drop_rows();
    CHECK(g_live_objects == 0 && g_live_strings == 0);

    /* the Game Type row: only on a circuit race's screen (the builder's kind 0), above Modded cars, said to the server like it */
    {
        static unsigned char activation[0x800];
        static int block[4];
        void *weak[2] = {activation, block};
        struct object *mode, *modded;
        g_alloc_fails = 0;
        memcpy(page + EVO_PAGE_EVENT, weak, sizeof weak);
        block[2] = 1;                                                                   /* the control block's strong count */
        *(int *)(activation + EVO_KIND) = 2;                                            /* point to point */
        evo_builder_hook(page, NULL, NULL, NULL);
        CHECK(g_row_count == 2 && g_evo_mode_row == NULL && strstr(g_log, "no Game Type row, it is not a circuit race (builder kind 2)") != NULL);
        drop_rows();
        *(int *)(activation + EVO_KIND) = 5;                                            /* the playground screen has its own Game Type row */
        evo_builder_hook(page, NULL, NULL, NULL);
        CHECK(g_row_count == 2 && g_evo_mode_row == NULL);
        drop_rows();
        *(int *)(activation + EVO_KIND) = 0;
        *(int *)(activation + EVO_KIND_OTHER) = EVO_KIND_THREE_ROWS;                    /* the builder's other branch has no Laps */
        evo_builder_hook(page, NULL, NULL, NULL);
        CHECK(g_row_count == 2 && g_evo_mode_row == NULL);
        drop_rows();
        *(int *)(activation + EVO_KIND_OTHER) = 0;
        block[2] = 0;                                                                   /* the activation is gone: nothing readable */
        evo_builder_hook(page, NULL, NULL, NULL);
        CHECK(g_row_count == 2 && g_evo_mode_row == NULL && strstr(g_log, "not readable") != NULL);
        drop_rows();
        block[2] = 1;
        evo_builder_hook(page, NULL, NULL, NULL);                                       /* a circuit */
        CHECK(g_row_count == 3 && !strcmp(g_rows[1]->text, "Car Class"));             /* Game Type goes on top, Modded cars at the end */
        mode = g_rows[0];
        modded = g_rows[2];
        CHECK(g_evo_mode_row == mode && g_evo_row == modded && strstr(g_log, "a circuit race: the Game Type row") != NULL);
        CHECK(mode->kind == K_ROW && mode->selected == 0 && mode->count == 1);
        CHECK(!strcmp(((struct object *)mode->parts[0])->text, "Game Type") && !strcmp(((struct object *)modded->parts[0])->text, "Modded cars"));
        list = mode->parts[1];
        CHECK(list->n == 2 && !strcmp(((struct object *)list->parts[0])->text, "Normal Race") &&
              !strcmp(((struct object *)list->parts[1])->text, "Last Man Standing") &&
              ((struct object *)list->parts[1])->value == 1);
        CHECK(g_live_strings == 0);
        /* Normal Race to begin with, every time; a change of our row is said at once, the other row's change is not the game type */
        CHECK(evo_mode_to_say(g_now) == 0 && evo_choice_to_say(g_now) == 0);
        InterlockedExchange(&g_evo_send_now, 0);
        set_row(mode, 1);
        CHECK(evo_mode_to_say(g_now) == 1 && evo_choice_to_say(g_now) == 0 && g_evo_send_now);
        InterlockedExchange(&g_evo_send_now, 0);
        set_row(modded, 1);
        CHECK(evo_mode_to_say(g_now) == 1 && evo_choice_to_say(g_now) == 1);
        set_row(mode, 0);
        CHECK(evo_mode_to_say(g_now) == 0);
        set_row(g_rows[1], 1);
        CHECK(evo_mode_to_say(g_now) == 0);                                              /* the game's own row is nobody's business */
        set_row(mode, 1);
        /* the leader starts the event: the choice is said for a while after, then no more; a new screen starts at Normal Race */
        mode->fn.fn(NULL, 1);
        modded->fn.fn(NULL, 0);
        CHECK(g_evo_mode_row == NULL && strstr(g_log, "started an event as Last Man Standing (#1)") != NULL);
        CHECK(evo_mode_to_say(g_now) == 1 && evo_mode_to_say(g_now + EVO_SAY_MS) == 1 && evo_mode_to_say(g_now + EVO_SAY_MS + 1) == EO_NONE);
        mode->fn.fn(NULL, 0);
        CHECK(evo_mode_to_say(g_now) == 0 && strstr(g_log, "started an event as a normal race (#2)") != NULL);
        drop_rows();
        evo_builder_hook(page, NULL, NULL, NULL);
        CHECK(g_row_count == 3 && evo_mode_to_say(g_now) == 0);
        drop_rows();
        memset(page + EVO_PAGE_EVENT, 0, sizeof weak);
        CHECK(g_live_objects == 0 && g_live_strings == 0);
    }

    /* a Last Man Standing pop-up (type 3): parsed only when it is this player's, signed, and recent; each id shown once */
    {
        unsigned char key[32], epoch[16], pkt[LMP_SIZE];
        unsigned i;
        lmp_t t;
        for (i = 0; i < 32; i++) key[i] = (unsigned char)i;
        for (i = 0; i < 16; i++) epoch[i] = (unsigned char)(16 + i);
        memset(pkt, 0, sizeof pkt);
        for (i = 0; i < 19; i++) pkt[i] = eo_header[i];
        pkt[9] = (unsigned char)(LMP_SIZE & 255); pkt[10] = (unsigned char)(LMP_SIZE >> 8); pkt[19] = 3;
        light_put64(pkt + 20, 0x9000123456789ull); light_put64(pkt + 28, 7);
        for (i = 0; i < 16; i++) pkt[36 + i] = epoch[i];
        pkt[52] = 5; pkt[56] = 2; pkt[57] = 0; pkt[58] = 10; pkt[59] = 10;
        memcpy(pkt + 60, "Eliminated", 10); memcpy(pkt + 88, "Fox is out", 10);
        hmac_sha256(key, 32, pkt, LMP_BASE, pkt + LMP_BASE);
        CHECK(lmp_parse(pkt, LMP_SIZE, key, 0x9000123456789ull, 9, epoch, &t) && t.id == 5 && t.kind == 2 && !strcmp(t.title, "Eliminated") && !strcmp(t.sub, "Fox is out"));
        CHECK(!lmp_parse(pkt, LMP_SIZE, key, 0x9000123456788ull, 9, epoch, &t));       /* another player's */
        CHECK(!lmp_parse(pkt, LMP_SIZE, key, 0x9000123456789ull, 6, epoch, &t));       /* a sequence number never asked */
        CHECK(!lmp_parse(pkt, LMP_SIZE, key, 0x9000123456789ull, 100, epoch, &t));     /* too old */
        pkt[60] ^= 1;
        CHECK(!lmp_parse(pkt, LMP_SIZE, key, 0x9000123456789ull, 9, epoch, &t));       /* changed on the way */
        pkt[60] ^= 1;
        pkt[19] = 2;
        CHECK(!lmp_parse(pkt, LMP_SIZE, key, 0x9000123456789ull, 9, epoch, &t));       /* not a pop-up */
        pkt[19] = 3;
        g_lmp_shown_test = 0;
        lmp_on(&t);
        lmp_on(&t);                                                                    /* the server repeats it: shown once */
        CHECK(g_lmp_shown_test == 1);
        t.id = 6;
        lmp_on(&t);
        CHECK(g_lmp_shown_test == 2);
    }

    /* the state datagram (type 4): the same length as a reply, parsed only when it is this player's, signed and recent */
    {
        unsigned char key[32], epoch[16], pkt[EO_REQUEST];
        unsigned i;
        lms_state_t s;
        for (i = 0; i < 32; i++) key[i] = (unsigned char)i;
        for (i = 0; i < 16; i++) epoch[i] = (unsigned char)(16 + i);
        memset(pkt, 0, sizeof pkt);
        for (i = 0; i < 19; i++) pkt[i] = eo_header[i];
        pkt[9] = EO_REQUEST; pkt[19] = 4;
        light_put64(pkt + 20, 0x9000123456789ull); light_put64(pkt + 28, 7);
        for (i = 0; i < 16; i++) pkt[36 + i] = epoch[i];
        pkt[52] = 2; pkt[53] = 2; pkt[54] = 4; pkt[55] = 4; pkt[56] = 0x2c; pkt[57] = 0x01;   /* cycle, last, 4th of 4, 30.0 s */
        hmac_sha256(key, 32, pkt, EO_BASE, pkt + EO_BASE);
        CHECK(lms_state_parse(pkt, EO_REQUEST, key, 0x9000123456789ull, 9, epoch, &s) && s.phase == 2 && s.flags == 2 && s.place == 4 && s.in == 4 && s.tenths == 300);
        CHECK(!lms_state_parse(pkt, EO_REQUEST, key, 0x9000123456788ull, 9, epoch, &s));      /* another player's */
        CHECK(!lms_state_parse(pkt, EO_REQUEST, key, 0x9000123456789ull, 100, epoch, &s));    /* too old */
        pkt[54] ^= 1;
        CHECK(!lms_state_parse(pkt, EO_REQUEST, key, 0x9000123456789ull, 9, epoch, &s));      /* changed on the way */
        pkt[54] ^= 1;
        pkt[19] = 2;
        CHECK(!lms_state_parse(pkt, EO_REQUEST, key, 0x9000123456789ull, 9, epoch, &s));      /* a reply is not a state */
        pkt[19] = 4;
        {
            unsigned char flags = 0;
            CHECK(!eo_response(pkt, EO_REQUEST, key, 0x9000123456789ull, 9, 0, epoch, &flags));   /* and a state is not a reply */
        }
    }

    /* what the HUD says in each phase */
    {
        lmh_view_t v;
        lms_state_t warm = {1, 0, 3, 5, 0}, cycle = {2, 0, 2, 5, 300}, last = {2, 2, 5, 5, 85}, out = {2, 1, 5, 4, 120}, duel = {3, 0, 1, 2, 0}, over = {4, 0, 1, 2, 0};
        lmh_view(&warm, 0, &v);
        CHECK(v.shown && !v.alert && !strcmp(v.t0, "WARMUP LAP") && !v.t1[0] && !v.chip[0] && !v.ring);
        lmh_view(&cycle, 0, &v);
        CHECK(v.shown && !v.alert && !strcmp(v.t0, "0:30") && !v.t1[0] && !v.chip[0] && !v.ring);
        lmh_view(&cycle, 1200, &v);                                            /* the countdown runs on from when the state came */
        CHECK(!strcmp(v.t0, "0:29"));
        lmh_view(&last, 0, &v);                                                /* last place, 8.5 s left: red, the ring is up */
        CHECK(v.alert && !strcmp(v.t0, "0:09") && !v.t1[0] && v.ring && !strcmp(v.big, "8.5"));
        last.tenths = 20; lmh_view(&last, 2000, &v);                                /* nothing left: no ring at 0 */
        CHECK(v.alert && !strcmp(v.t0, "0:00") && !v.ring);
        last.tenths = 250;
        lmh_view(&last, 0, &v);                                                /* last but with 25 s to go: red card, no ring yet */
        CHECK(v.alert && v.ring == 0 && !strcmp(v.t0, "0:25"));
        lmh_view(&out, 0, &v);
        CHECK(v.alert && !strcmp(v.t0, "ELIMINATED") && !v.t1[0] && !v.chip[0] && !v.ring);
        lmh_view(&duel, 0, &v);
        CHECK(v.shown && !v.alert && !v.t0[0] && !v.t1[0] && !v.chip[0]);          /* the final lap says nothing */
        lmh_view(&over, 0, &v);
        CHECK(v.shown && !v.t0[0]);
        lmh_view(&cycle, LMH_SILENT_MS + 1, &v);                               /* silence: nothing shown */
        CHECK(!v.shown);
        lmh_view(NULL, 0, &v);
        CHECK(!v.shown);
    }

    {   /* Last Man Standing picked: Teams (index 2) and Laps (index 6) go off a screen of the 8 expected rows, and nothing is taken off any other */
        static const char *const names[8] = {"Game Type", "Car Class", "Teams", "Weather", "Time of Day", "Collisions", "Laps", "Modded cars"};
        int i;
        g_row_count = 0;
        for (i = 0; i < 8; i++) {
            struct object *r = new_object(K_ROW);
            strcpy(r->text, names[i]);
            r->count = 2;                       /* the collection's and a spare: the fake release drops one */
            g_rows[g_row_count++] = r;
        }
        g_evo_collection = (void *)g_rows;
        InterlockedExchange(&g_evo_hidden, 0);
        evo_hide_rows();
        CHECK(g_row_count == 6 && !strcmp(g_rows[0]->text, "Game Type") && !strcmp(g_rows[1]->text, "Car Class") && !strcmp(g_rows[2]->text, "Weather") &&
              !strcmp(g_rows[3]->text, "Time of Day") && !strcmp(g_rows[4]->text, "Collisions") && !strcmp(g_rows[5]->text, "Modded cars"));
        evo_hide_rows();                        /* once */
        CHECK(g_row_count == 6);
        InterlockedExchange(&g_evo_hidden, 0);
        evo_hide_rows();                        /* 6 rows are not the 8 expected: left alone */
        CHECK(g_row_count == 6 && strstr(g_log, "has 6 rows, not the 8") != NULL);
        InterlockedExchange(&g_evo_hidden, 1);               /* Normal Race again: the two rows come back where they were */
        evo_show_rows();
        CHECK(g_row_count == 8 && !strcmp(g_rows[2]->text, "Teams") && !strcmp(g_rows[6]->text, "Laps") && !strcmp(g_rows[7]->text, "Modded cars") && !strcmp(g_rows[1]->text, "Car Class"));
    }

    printf(failed ? "event options: %d check(s) FAILED\n" : "event options: all checks passed\n", failed);
    return failed != 0;
}
