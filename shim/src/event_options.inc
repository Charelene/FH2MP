/* FH2 1.0.0.64: a "Modded cars" row on the session leader's Event Options screen, so the leader says per event whether car packs' own cars may
 * race (today they never do: game.CustomCar on the server, "pickerpi: custom cars out of online events" here).
 *
 * How the screen gets its rows [C: disassembly of the exe; S: seen in a game 2026-11-15 with a probe that added two rows, started two events
 * with them and opened the screen twice, beside FH2 Extra Options 0.6.1]:
 *   - Event Options is OnlineEventOptions (Scenes/Anthem/A_OnlineEventOptions.xaml, vftable +2e0cbd8). One function, +d78e50, makes all of its
 *     rows each time the screen opens; which rows depends on the event (five for a point-to-point race: Car Class, Teams, Weather, Time of Day,
 *     Collisions; a circuit adds Laps). It is called from one place, +d8200d.
 *   - A row is an OnlineEventOptionsItem (vftable +2e0c898, 0xa8 bytes) in the collection at page+0x410: Title +0x70, SelectedIndex +0x78, the
 *     choices (Data) +0x80, and a std::function<void(NetworkRouteActivationComponent::LaunchOptions &, int)> at +0x88.
 *     +d709f0 (out, &title, selected, &choices, &function) makes one, +d6e650 (collection, row) adds it.
 *   - The title is a String made from a display string: MakeDisplayString +323310 (out, text, -1), then +140af10 (out, &display string).
 *   - The choices are a list like the game's EnumDataSource<PlaygroundTypeOptions> (constructor +d63cc0): 0x58 bytes allocated (+14424e0) as
 *     the type +1476110 gives, the base constructor +aefd60, five vftables (+0, +0x30, +0x38, +0x40, +0x48), then one entry per choice, made by
 *     +c65b90 (out, &value, &display string) and put in by +b52170 (list, index, entry).
 *   - When the leader starts the event, +d6f470 calls every row's function with the row's SelectedIndex, and stops the game (bad_function_call)
 *     at a row whose function is empty. So the row carries one: the game's own wrapper for a plain function pointer (vftable +2e105c0, the
 *     pointer at +8; its call +17f1410 is fn(LaunchOptions &, index)), laid out in the std::function's own space with the pointer to it at
 *     +0x18, exactly as the builder lays out its own at +d78f69. The game copies and destroys it with its own code.
 *   - Objects are counted at +0x10 and freed by +257730 when the count reaches 0; a display string is released through its vftable (+0x18).
 *
 * FH2 Extra Options (0.6.x) replaces the builder's one call (+d8200d, its "offline_events_division_thunk") with a function that runs the builder
 * and then changes rows itself, with these same game functions. So the builder is hooked here, not its call: the row is added right after the
 * game's own rows and before whatever Extra Options does, and neither mod's hook overlaps the other's.
 *
 * What this does: after the game has made its rows, in a network session whose server answers event options (eventopts_sync.inc: not a Road
 * Trip session, not a server without them), it adds "Modded cars" with "Not allowed" (the default, every time) and "Allowed". When the event
 * is started the row's function hands the leader's choice to eventopts_sync.inc, which says it to the server for a few seconds; the server
 * makes it the event's setting and tells every game of the session. FH2MP_NO_EVENTOPTS=1 turns the row and the channel off.
 *
 * The Game Type row (Last Man Standing, the game's cut Elimination mode; native/internal/game/lastman.go): on a circuit race's screen only, the
 * same row with "Normal Race" (the default, every time) and "Last Man Standing", added before Modded cars so it sits above it. The game's own
 * screens have a Game Type row on the playground screen only (King, Infection), none on a race. Which kind of screen this is, is what the
 * builder switches on (the int at +0x758 of the object the page's weak pointer at +0x418 holds, read the way the builder reads it): 0 = the
 * branch that makes Car Class, Teams, Weather, Time of Day, Collisions and Laps (a circuit), 2 = the same without Laps (point to point),
 * 5 = the playground branch with its own Game Type row [C: the branches; I: that 0 and 2 are circuit and point to point]. The row's setting is
 * said to the server like the Modded cars row's (byte 53 of the request, eventopts_sync.inc) and the server writes end condition 3 into the
 * lobby's options. A screen that is not a circuit says Normal Race. The first screens of each kind are logged with the number the builder
 * switched on, so a game shows whether the reading is right.
 *
 * The row while the screen is open [C: disassembly]. A row's SelectedIndex is set through one function, the property's setter +d91c40
 * (property, row, boxed value: it stores the int at row+0x78 and raises the change). It is hooked: when the row it sets is ours (the pointer
 * kept from the builder, and its function still ours) the new setting goes to eventopts_sync.inc at once, so the server, and through it the
 * other players' games, know what the leader is about to start with before Start is pressed.
 *
 * The wrench on the invite toast [C: disassembly; not seen in a game]. The toast of a race event (race_toast.inc) is built by
 * NetworkRaceStartingPromptComponent::OnShowPrompt (+8193d0) on its popup object: it empties Text (+0x138; stored at +81951e, the property
 * +792be0) and sets TitlePreGamertag (+0x120), each followed by the change notice +40a730 (object, property). The layout (fh2mp_mod.c
 * ui_race_toast_layout) has a wrench in front of the event's name that is collapsed while Text is empty, the rule the file's own optional
 * text uses. The notice for TitlePreGamertag (the call at +819801) is hooked: when the newest answer of the server says this session's event
 * takes modded cars, or that a player has the row on Allowed right now, Text becomes a single space (made as the row's title is made) and
 * its own change notice follows, so the wrench shows. Text is only drawn once the player has accepted, where a space shows nothing.
 *
 * Safe by default: every function called and the two vftable sets are byte-checked before the hook goes in, and any mismatch leaves the screen
 * as the game makes it. At a call the page's collection is read through read_game_memory first. The game's functions are called as the builder
 * calls them, on the thread the builder runs on. */
#define EVO_BUILDER_RVA 0xd78e50u        /* OnlineEventOptions: make the rows */
#define EVO_MAKE_ROW_RVA 0xd709f0u       /* (out, &title, selected, &choices, &function) */
#define EVO_ADD_ROW_RVA 0xd6e650u        /* (collection, row) */
#define EVO_MAKE_STRING_RVA 0x323310u    /* MakeDisplayString(out, text, length) */
#define EVO_TEXT_FROM_RVA 0x140af10u     /* (out, &display string): the String a row or a choice shows */
#define EVO_FREE_RVA 0x257730u           /* an object whose count reached 0 */
#define EVO_LIST_TYPE_RVA 0x1476110u     /* the type the choice lists are allocated as */
#define EVO_ALLOC_RVA 0x14424e0u         /* alloc(size, type) */
#define EVO_LIST_BASE_RVA 0xaefd60u      /* the choice lists' base constructor */
#define EVO_ENTRY_RVA 0xc65b90u          /* (out, &value, &display string): one choice */
#define EVO_INSERT_RVA 0xb52170u         /* (list, index, choice) */
#define EVO_LIST_CTOR_LEA_RVA 0xd63cddu  /* EnumDataSource<PlaygroundTypeOptions>'s constructor loading its first vftable */
#define EVO_FN_VTABLE_RVA 0x2e105c0u     /* std::function's wrapper for a plain function (LaunchOptions &, int) */
#define EVO_FN_CALL_RVA 0x17f1410u       /* its call, the third vftable entry */
#define EVO_START_RVA 0xd6f4c7u          /* the start of the event reading a row's SelectedIndex and function */
#define EVO_SELECTED_SET_RVA 0xd91c40u   /* a row's SelectedIndex setter (property, row, boxed value) */
#define EVO_TOAST_SITE_RVA 0x819801u     /* OnShowPrompt: the change notice for TitlePreGamertag */
#define EVO_TOAST_STORE_RVA 0x81951eu    /* OnShowPrompt: mov [rdi+0x138],rbx, the popup's Text */
#define EVO_NOTIFY_RVA 0x40a730u         /* (object, property): a property changed */
#define EVO_TEXT_PROP_RVA 0x792be0u      /* the popup's Text property */
#define EVO_TOAST_TEXT 0x138u
#define EVO_ROW_SELECTED 0x78u
#define EVO_ROW_FN_IMPL 0xa0u            /* the row's function: the pointer to its wrapper, whose +8 is the plain function */
#define EVO_PAGE_ROWS 0x410u
#define EVO_PAGE_EVENT 0x418u            /* the page's TWeakPtr to the activation the screen is for: the object, then its control block (strong count at +8) */
#define EVO_KIND 0x758u                  /* int in that object, what the builder switches on [C: disassembly; the meaning I]: 0 circuit (its rows end with Laps), 2 point to point, 5 playground */
#define EVO_KIND_OTHER 0x738u            /* int in that object: 0x24 takes the builder's three-row branch (Car Class, Teams, Collisions) */
#define EVO_KIND_CIRCUIT 0
#define EVO_KIND_THREE_ROWS 0x24
#define EVO_LIST_SIZE 0x58u
#define EVO_COUNT 0x10u

static const unsigned g_evo_list_vtable_rva[5] = {0x2e0e750u, 0x2e0e7c8u, 0x2e0e828u, 0x2e0e840u, 0x2e0e860u};
static const unsigned g_evo_list_vtable_at[5] = {0, 0x30, 0x38, 0x40, 0x48};

/* The game's functions this calls (filled from the image once the bytes are checked; a test fills in its own). */
struct evo_game {
    void **(*make_string)(void **out, const char *text, int length);
    void **(*text_from)(void **out, void **display);
    void (*free_object)(void *object);
    void *(*list_type)(void);
    void *(*alloc)(unsigned long long size, void *type);
    void *(*list_base)(void *list);
    void **(*make_entry)(void **out, int *value, void **display);
    void (*insert)(void *list, int index, void *entry);
    void **(*make_row)(void **out, void **title, int selected, void **choices, void *function);
    int (*add_row)(void *collection, void *row);
    void (*insert_row)(void *collection, int index, void *row);
    int (*row_count)(void *collection);
    void (*remove_row)(void *collection, int index);
    void *(*row_at)(void *collection, int index);
    void (*notify)(void *object, void *property);
    void *(*text_property)(void);
    void *list_vtable[5];
    void *fn_vtable;
};

/* std::function<void(LaunchOptions &, int)> holding a plain function: the wrapper in the function's own space, the pointer to it at +0x18. */
struct evo_fn {
    void *vtable;
    void (*fn)(void *launch_options, int index);
    void *unused;
    void *impl;
};

typedef void *(*evo_builder_fn)(void *page, void *b, void *c, void *d);

static struct evo_game g_evo;
static evo_builder_fn g_evo_builder_orig;
static const unsigned char *g_evo_img;
static volatile LONG g_evo_added, g_evo_started, g_evo_no_rows, g_evo_wrenches;
static void *volatile g_evo_row;   /* our row on the Event Options that is open (never used as an object: only compared and read safely) */
static void *volatile g_evo_mode_row;   /* our Game Type row on it, NULL: none */
static void *volatile g_evo_collection;   /* the row collection of the open screen */
static volatile LONG g_evo_hidden;       /* Teams and Laps were taken off the open screen */
static void *g_evo_saved[2];            /* the Teams and Laps rows taken off the screen, to put back */
static volatile LONG g_evo_mode_rows, g_evo_mode_started, g_evo_kinds_told;

/* The page's row collection's own insert (vtable +0x40), what the game's add_row calls with the count as the index. */
static void evo_game_insert_row(void *collection, int index, void *row)
{
    void **vtable = *(void ***)collection;
    ((void (*)(void *, int, void *))vtable[0x40 / 8])(collection, index, row);
}

static int evo_game_row_count(void *collection)
{
    void *list = NULL;
    int n = -1;
    if (!read_game_memory((const unsigned char *)collection + 80, &list, sizeof list) || !list || !read_game_memory((const unsigned char *)list + 0x30, &n, sizeof n)) {
        return -1;
    }
    return n;
}

/* ObservableCollection<OnlineEventOptionsItem>::RemoveItemAt, vtable slot 12 (game+0xd90420) */
/* The item at index: the collection's list (+0x50), its array object (+0x28), its items (+0x28) [C: RemoveItemAt] */
static void *evo_game_row_at(void *collection, int index)
{
    void *list = NULL, *array = NULL, *items = NULL, *row = NULL;
    if (!read_game_memory((const unsigned char *)collection + 80, &list, sizeof list) || !list || !read_game_memory((const unsigned char *)list + 0x28, &array, sizeof array) ||
        !array || !read_game_memory((const unsigned char *)array + 0x28, &items, sizeof items) || !items ||
        !read_game_memory((const unsigned char *)items + 8 * (unsigned)index, &row, sizeof row)) {
        return NULL;
    }
    return row;
}

static void evo_game_remove_row(void *collection, int index)
{
    void **vtable = *(void ***)collection;
    ((void (*)(void *, int))vtable[0x60 / 8])(collection, index);
}

static void evo_release(void *object)
{
    if (object && InterlockedDecrement((volatile LONG *)((unsigned char *)object + EVO_COUNT)) == 0) {
        g_evo.free_object(object);
    }
}

static void evo_release_string(void *display)
{
    if (display) {
        (*(void (***)(void *))display)[3](display);
    }
}

/* The row's function: the game calls it with the row's SelectedIndex when the leader starts the event. */
static void evo_on_start(void *launch_options, int index)
{
    LONG n = InterlockedIncrement(&g_evo_started);
    (void)launch_options;
    g_evo_row = NULL;
    evo_leader_chose(index == 1);
    if (n <= 20 || n % 100 == 0) {
        log_begin();
        log_raw("eventopts: the leader started an event with Modded cars ");
        log_raw(index == 1 ? "allowed" : "not allowed");
        log_raw(" (#");
        log_dec((unsigned long)n);
        log_raw("); the server is told\n");
    }
}

/* The Game Type row's function: the game calls it with the row's SelectedIndex when the leader starts the event. */
static void evo_on_mode_start(void *launch_options, int index)
{
    LONG n = InterlockedIncrement(&g_evo_mode_started);
    (void)launch_options;
    g_evo_mode_row = NULL;
    evo_mode_chose(index == 1);
    if (n <= 20 || n % 100 == 0) {
        log_begin();
        log_raw("eventopts: the leader started an event as ");
        log_raw(index == 1 ? "Last Man Standing" : "a normal race");
        log_raw(" (#");
        log_dec((unsigned long)n);
        log_raw("); the server is told\n");
    }
}

/* A choice list of `n` texts, made as EnumDataSource<PlaygroundTypeOptions>'s constructor makes its own. -> the list, holding one count. */
static void *evo_choices(const char *const *texts, int n)
{
    void *list = g_evo.alloc(EVO_LIST_SIZE, g_evo.list_type());
    int i;
    if (!list) {
        return NULL;
    }
    g_evo.list_base(list);
    for (i = 0; i < 5; i++) {
        *(void **)((unsigned char *)list + g_evo_list_vtable_at[i]) = g_evo.list_vtable[i];
    }
    for (i = 0; i < n; i++) {
        int value = i;
        void *name = NULL, *entry = NULL;
        g_evo.make_string(&name, texts[i], -1);
        g_evo.make_entry(&entry, &value, &name);
        if (entry) {
            g_evo.insert(list, i, entry);
        }
        evo_release(entry);
        evo_release_string(name);
    }
    return list;
}

/* Adds one row with two choices (the first is the default) to the page's rows, made as the game's builder makes its own. -> the row (only for
 * comparing: the collection holds it), NULL when none was added. */
static void *evo_add_choice_row(void *collection, const char *title_text, const char *const *choices, int n, void (*on_start)(void *, int), int top)
{
    void *list, *name = NULL, *title = NULL, *row = NULL;
    struct evo_fn fn;

    list = evo_choices(choices, n);
    if (!list) {
        return NULL;
    }
    g_evo.make_string(&name, title_text, -1);
    g_evo.text_from(&title, &name);
    fn.vtable = g_evo.fn_vtable;
    fn.fn = on_start;
    fn.unused = NULL;
    fn.impl = &fn;
    g_evo.make_row(&row, &title, 0, &list, &fn);   /* takes the function out of `fn` */
    if (row) {
        if (top) {
            g_evo.insert_row(collection, 0, row);       /* the game's own add is an insert at the end: Collection vtable +0x40 (collection, index, row) */
        } else {
            g_evo.add_row(collection, row);
        }
    }
    evo_release(row);
    evo_release(title);
    evo_release_string(name);
    evo_release(list);
    return row;
}

/* 1 when this screen is for a closed circuit race (the builder's branch that ends its rows with Laps), the only place Last Man Standing is
 * offered: the game's own preset for the mode filters tracks to circuits (GameOptionPresets.xml, TrackFilterType Circuit). *kind gets what the
 * builder switches on (-1 when it could not be read). Read the way the builder reads it: through the page's weak pointer, only while the
 * control block still has a strong count. */
static int evo_is_circuit(const void *page, int *kind)
{
    void *weak[2] = {NULL, NULL};
    int strong = 0, k = -1, other = 0;

    *kind = -1;
    if (!page || !read_game_memory((const unsigned char *)page + EVO_PAGE_EVENT, weak, sizeof weak) || !weak[0] || !weak[1] ||
        !read_game_memory((const unsigned char *)weak[1] + 8, &strong, sizeof strong) || strong <= 0 ||
        !read_game_memory((const unsigned char *)weak[0] + EVO_KIND, &k, sizeof k) ||
        !read_game_memory((const unsigned char *)weak[0] + EVO_KIND_OTHER, &other, sizeof other)) {
        return 0;
    }
    *kind = k;
    return k == EVO_KIND_CIRCUIT && other != EVO_KIND_THREE_ROWS;
}

/* Adds our rows to the page's rows: Game Type (circuit races only), then Modded cars. -> 1 when the Modded cars row is there. */
static int evo_add_row(void *page)
{
    static const char *const modded[2] = {"Not allowed", "Allowed"};
    static const char *const modes[2] = {"Normal Race", "Last Man Standing"};
    void *collection = NULL, *row;
    int kind;

    if (!page || !read_game_memory((const unsigned char *)page + EVO_PAGE_ROWS, &collection, sizeof collection) || !collection) {
        if (InterlockedIncrement(&g_evo_no_rows) == 1) {
            log_begin();
            log_raw("eventopts: the Event Options page has no row collection where it is expected, the row is not added\n");
        }
        return 0;
    }
    evo_release(g_evo_saved[0]);       /* rows kept from a screen that was closed while they were off */
    evo_release(g_evo_saved[1]);
    g_evo_saved[0] = g_evo_saved[1] = NULL;
    g_evo_collection = collection;
    InterlockedExchange(&g_evo_hidden, 0);
    g_evo_mode_row = NULL;
    if (evo_is_circuit(page, &kind)) {
        g_evo_mode_row = evo_add_choice_row(collection, "Game Type", modes, 2, evo_on_mode_start, 1);
        if (g_evo_mode_row) {
            LONG n = InterlockedIncrement(&g_evo_mode_rows);
            if (n <= 20 || n % 100 == 0) {
                log_begin();
                log_raw("eventopts: a circuit race: the Game Type row (Normal Race, Last Man Standing) is on Event Options (#");
                log_dec((unsigned long)n);
                log_raw(")\n");
            }
        }
    } else if (InterlockedIncrement(&g_evo_kinds_told) <= 8) {
        log_begin();
        log_raw("eventopts: this Event Options has no Game Type row, it is not a circuit race (builder kind ");
        log_dec((unsigned long)(kind < 0 ? 0xffffffffu : (unsigned)kind));
        log_raw(kind < 0 ? ", not readable)\n" : ")\n");
    }
    row = evo_add_choice_row(collection, "Modded cars", modded, 2, evo_on_start, 0);
    g_evo_row = row;
    return row != NULL;
}

/* 1 when this game is in a network session (the test has its own). */
static int evo_in_session(const unsigned char *img);

static void *evo_builder_hook(void *page, void *b, void *c, void *d)
{
    void *ret = g_evo_builder_orig(page, b, c, d);
    if (evo_server_answers() && evo_in_session(g_evo_img) && evo_add_row(page)) {
        LONG n = InterlockedIncrement(&g_evo_added);
        evo_screen_opened();
        if (n <= 20 || n % 100 == 0) {
            log_begin();
            log_raw("eventopts: Event Options opened, the Modded cars row is on it (#");
            log_dec((unsigned long)n);
            log_raw(")\n");
        }
    }
    return ret;
}

/* ---- the row while the screen is open ---- */
typedef void *(*evo_selected_fn)(void *property, void *row, void *value);
static evo_selected_fn g_evo_selected_orig;

/* Last Man Standing picked: Teams (index 2) and Laps (index 6) mean nothing in it, the server sets both, so they go off the screen. Only on the screen
 * as the builder and ours make it (Game Type, Car Class, Teams, Weather, Time of Day, Collisions, Laps, Modded cars: 8 rows), anything else is left as it is.
 * The rows stay off until the screen is opened again. */
static void evo_hide_rows(void)
{
    void *collection = g_evo_collection;
    int n;
    if (!collection || InterlockedCompareExchange(&g_evo_hidden, 1, 0)) {
        return;
    }
    n = g_evo.row_count(collection);
    log_begin();
    if (n != 8) {
        log_raw("eventopts: Last Man Standing picked, but the screen has ");
        log_dec((unsigned long)(n < 0 ? 0 : n));
        log_raw(" rows, not the 8 it is expected to have: Teams and Laps stay\n");
        return;
    }
    /* the two rows are kept (one more count each) so that Normal Race can put them back */
    g_evo_saved[1] = g_evo.row_at(collection, 6);
    g_evo_saved[0] = g_evo.row_at(collection, 2);
    if (g_evo_saved[1]) InterlockedIncrement((volatile LONG *)((unsigned char *)g_evo_saved[1] + EVO_COUNT));
    if (g_evo_saved[0]) InterlockedIncrement((volatile LONG *)((unsigned char *)g_evo_saved[0] + EVO_COUNT));
    g_evo.remove_row(collection, 6);
    g_evo.remove_row(collection, 2);
    log_raw("eventopts: Last Man Standing picked: the Laps and Teams rows are off the screen\n");
}

/* Normal Race picked again: Teams goes back to index 2 and Laps to index 6, where they were, and the extra counts are given back. */
static void evo_show_rows(void)
{
    void *collection = g_evo_collection;
    if (!collection || !InterlockedCompareExchange(&g_evo_hidden, 0, 1)) {
        return;
    }
    if (g_evo_saved[0] && g_evo_saved[1] && g_evo.row_count(collection) == 6) {
        g_evo.insert_row(collection, 2, g_evo_saved[0]);
        g_evo.insert_row(collection, 6, g_evo_saved[1]);
        log_begin();
        log_raw("eventopts: Normal Race picked: the Teams and Laps rows are back on the screen\n");
    }
    evo_release(g_evo_saved[0]);
    evo_release(g_evo_saved[1]);
    g_evo_saved[0] = g_evo_saved[1] = NULL;
}

static void *evo_selected_hook(void *property, void *row, void *value)
{
    void *ret = g_evo_selected_orig(property, row, value), *impl = NULL, *fn = NULL;
    int index = -1;
    if (row && (row == g_evo_row || row == g_evo_mode_row) && read_game_memory((const unsigned char *)row + EVO_ROW_FN_IMPL, &impl, sizeof impl) && impl &&
        read_game_memory((const unsigned char *)impl + 8, &fn, sizeof fn) && read_game_memory((const unsigned char *)row + EVO_ROW_SELECTED, &index, sizeof index)) {
        if (row == g_evo_row && fn == (void *)evo_on_start) {
            evo_row_set(index);
        } else if (row == g_evo_mode_row && fn == (void *)evo_on_mode_start) {
            evo_mode_set(index);
            if (index == 1) {
                evo_hide_rows();
            } else if (index == 0) {
                evo_show_rows();
            }
        }
    }
    return ret;
}

/* ---- the wrench on the invite toast ---- */
typedef void (*evo_notify_fn)(void *object, void *property);
static evo_notify_fn g_evo_toast_orig;

static void evo_toast_hook(void *popup, void *property)
{
    void *old = NULL, *name = NULL, *text = NULL;
    g_evo_toast_orig(popup, property);
    if (!g_evo_invite_modded || !g_rt_layout || !popup || !read_game_memory((const unsigned char *)popup + EVO_TOAST_TEXT, &old, sizeof old)) {
        return;
    }
    g_evo.make_string(&name, " ", -1);
    g_evo.text_from(&text, &name);
    if (text) {
        LONG n = InterlockedIncrement(&g_evo_wrenches);
        *(void **)((unsigned char *)popup + EVO_TOAST_TEXT) = text;   /* the popup takes the count text_from gave */
        evo_release(old);
        g_evo.notify(popup, g_evo.text_property());
        if (n <= 20 || n % 100 == 0) {
            log_begin();
            log_raw("eventopts: an invite toast shows the wrench: the event takes modded cars (#");
            log_dec((unsigned long)n);
            log_raw(")\n");
        }
    }
    evo_release_string(name);
}

#ifndef EVO_TEST
static int evo_in_session(const unsigned char *img)
{
    return ppi_in_session(img);
}

/* A Last Man Standing pop-up on the game's own HUD notification (FH2 Mod Platform show_toast, API 10): a picture, a title and a line, bottom centre over the
 * driving view. The kind picks the key (a newer one of the same kind replaces a waiting one) and the sound. Nothing is shown when the platform is older or
 * the player turned mod pop-ups off (the call returns 0 and the platform logs why). */
static void lmp_show(const lmp_t *t)
{
    static const char *const keys[4] = {"lms_info", "lms_warn", "lms_out", "lms_win"};
    FH2Toast toast;
    int shown;

    if (t->kind == 2) {                 /* "<name> eliminated!": the HUD layer's pop-up, the name in the game's yellow (lms_hud.inc) */
        int n = lstrlenA(t->title);
        if (n > 12 && !lstrcmpA(t->title + n - 12, " eliminated!")) {
            char name[LMP_TITLE + 1];
            lstrcpynA(name, t->title, n - 12 + 1);
            if (lmh_popup(name, GetTickCount64())) {
                log_begin();
                log_raw("eventopts: Last Man Standing pop-up #");
                log_dec((unsigned long)t->id);
                log_raw(" on the HUD: ");
                log_raw(t->title);
                log_raw("\n");
                return;
            }
        }
    }
    if (!g_api || g_api->api_version < 10 || !g_api->show_toast) {
        return;
    }
    memset(&toast, 0, sizeof toast);
    toast.size = sizeof toast;
    toast.key = keys[t->kind & 3];
    toast.title = t->title;
    toast.subtitle = t->sub[0] ? t->sub : NULL;
    toast.icon = t->icon;
    toast.sound = t->kind == 0 ? 0 : (t->kind == 2 ? FH2_SOUND_ERROR : FH2_SOUND_NOTIFY);
    toast.expire_s = 8;
    shown = g_api->show_toast(g_mod, &toast);
    log_begin();
    log_raw("eventopts: Last Man Standing pop-up #");
    log_dec((unsigned long)t->id);
    log_raw(shown ? " queued: " : " not shown (the platform refused it): ");
    log_raw(t->title);
    log_raw(" / ");
    log_raw(t->sub);
    log_raw("\n");
}

/* The early notice and the toast's wrench: each needs its own code to be as expected; without it only that part is off. */
static void patch_event_options_invite(unsigned char *img)
{
    static const unsigned char setter[16] = {0x40, 0x53, 0x48, 0x83, 0xec, 0x20, 0x41, 0x8b, 0x40, 0x28, 0x48, 0x8b, 0xda, 0x39, 0x42, 0x78};
    static const unsigned char site[5] = {0xe8, 0x2a, 0x0f, 0xbf, 0xff};
    static const unsigned char store[7] = {0x48, 0x89, 0x9f, 0x38, 0x01, 0x00, 0x00};
    static const unsigned char notify[16] = {0x40, 0x57, 0x48, 0x83, 0xec, 0x60, 0x48, 0xc7, 0x44, 0x24, 0x20, 0xfe, 0xff, 0xff, 0xff, 0x48};
    static const unsigned char prop[16] = {0x40, 0x57, 0x48, 0x83, 0xec, 0x30, 0x48, 0xc7, 0x44, 0x24, 0x20, 0xfe, 0xff, 0xff, 0xff, 0x48};

    if (code_is("eventopts", "a row's SelectedIndex setter", img, EVO_SELECTED_SET_RVA, setter, sizeof setter) &&
        plat_hook("eventopts: a row's SelectedIndex", img + EVO_SELECTED_SET_RVA, (void *)evo_selected_hook, (void **)&g_evo_selected_orig)) {
        log_begin();
        log_raw("hook: eventopts: the server hears the Modded cars row as the leader sets it, before Start (game+0xd91c40)\n");
    }
    if (code_is("eventopts", "the invite toast's change notice", img, EVO_TOAST_SITE_RVA, site, sizeof site) &&
        code_is("eventopts", "the invite toast's Text", img, EVO_TOAST_STORE_RVA, store, sizeof store) &&
        code_is("eventopts", "the change notice", img, EVO_NOTIFY_RVA, notify, sizeof notify) &&
        code_is("eventopts", "the popup's Text property", img, EVO_TEXT_PROP_RVA, prop, sizeof prop)) {
        g_evo.notify = (void (*)(void *, void *))(void *)(img + EVO_NOTIFY_RVA);
        g_evo.text_property = (void *(*)(void))(void *)(img + EVO_TEXT_PROP_RVA);
        if (plat_hook_call("eventopts: the invite toast's wrench", img + EVO_TOAST_SITE_RVA, (void *)evo_toast_hook, (void **)&g_evo_toast_orig)) {
            log_begin();
            log_raw("hook: eventopts: a race invite toast shows a wrench when its event takes modded cars (game+0x819801)\n");
        }
    }
}

static int patch_event_options(void)
{
    static const struct { unsigned rva; unsigned char n; const char *what; unsigned char code[17]; } checks[] = {
        {EVO_BUILDER_RVA, 16, "OnlineEventOptions row builder", {0x40, 0x55, 0x53, 0x56, 0x57, 0x41, 0x54, 0x41, 0x56, 0x41, 0x57, 0x48, 0x8d, 0xac, 0x24, 0xf0}},
        {EVO_MAKE_ROW_RVA, 16, "make a row", {0x48, 0x8b, 0xc4, 0x48, 0x89, 0x48, 0x08, 0x57, 0x41, 0x56, 0x41, 0x57, 0x48, 0x83, 0xec, 0x30}},
        {EVO_ADD_ROW_RVA, 16, "add a row", {0x40, 0x53, 0x48, 0x83, 0xec, 0x20, 0x48, 0x8b, 0x41, 0x50, 0x4c, 0x8b, 0x09, 0x4c, 0x8b, 0xc2}},
        {EVO_MAKE_STRING_RVA, 15, "MakeDisplayString", {0x40, 0x57, 0x48, 0x83, 0xec, 0x30, 0x48, 0xc7, 0x44, 0x24, 0x28, 0xfe, 0xff, 0xff, 0xff}},
        {EVO_TEXT_FROM_RVA, 16, "a row's text", {0x48, 0x89, 0x4c, 0x24, 0x08, 0x57, 0x48, 0x83, 0xec, 0x30, 0x48, 0xc7, 0x44, 0x24, 0x28, 0xfe}},
        {EVO_FREE_RVA, 16, "free an object", {0x40, 0x53, 0x48, 0x83, 0xec, 0x20, 0x48, 0x8b, 0xd9, 0xe8, 0xb2, 0xa2, 0x1f, 0x01, 0x48, 0x85}},
        {EVO_LIST_TYPE_RVA, 8, "the choice list type", {0x48, 0x8d, 0x05, 0x49, 0x10, 0x21, 0x02, 0xc3}},
        {EVO_ALLOC_RVA, 16, "alloc", {0x48, 0x89, 0x5c, 0x24, 0x08, 0x57, 0x48, 0x83, 0xec, 0x20, 0x48, 0x8b, 0x05, 0x6f, 0x97, 0x26}},
        {EVO_LIST_BASE_RVA, 16, "the choice list base constructor", {0x48, 0x89, 0x4c, 0x24, 0x08, 0x55, 0x56, 0x57, 0x48, 0x83, 0xec, 0x30, 0x48, 0xc7, 0x44, 0x24}},
        {EVO_ENTRY_RVA, 16, "make a choice", {0x40, 0x57, 0x41, 0x56, 0x41, 0x57, 0x48, 0x83, 0xec, 0x40, 0x48, 0xc7, 0x44, 0x24, 0x28, 0xfe}},
        {EVO_INSERT_RVA, 16, "put a choice in", {0x48, 0x8b, 0xc4, 0x57, 0x48, 0x81, 0xec, 0x80, 0x00, 0x00, 0x00, 0x48, 0xc7, 0x40, 0x98, 0xfe}},
        {EVO_LIST_CTOR_LEA_RVA, 7, "the choice list's first vftable", {0x48, 0x8d, 0x05, 0x6c, 0xaa, 0x0a, 0x02}},
        {EVO_FN_CALL_RVA, 16, "the function wrapper's call", {0x48, 0x8b, 0xc2, 0x41, 0x8b, 0x10, 0x4c, 0x8b, 0xc9, 0x48, 0x8b, 0xc8, 0x49, 0xff, 0x61, 0x08}},
        {EVO_START_RVA, 17, "the start of the event", {0x8b, 0x42, 0x78, 0x89, 0x44, 0x24, 0x70, 0x48, 0x8b, 0x8a, 0xa0, 0x00, 0x00, 0x00, 0x48, 0x85, 0xc9}},
    };
    unsigned char *img = find_fh2_image();
    void *call = NULL;
    unsigned i;

    if (!img) {
        return 0;
    }
    for (i = 0; i < sizeof checks / sizeof checks[0]; i++) {
        if (!code_is("eventopts", checks[i].what, img, checks[i].rva, checks[i].code, checks[i].n)) {
            return 0;
        }
    }
    if (!read_game_memory(img + EVO_FN_VTABLE_RVA + 2 * sizeof(void *), &call, sizeof call) || call != (void *)(img + EVO_FN_CALL_RVA)) {
        log_begin();
        log_raw("eventopts: not patched, the function wrapper's vftable at game+0x");
        log_hex(EVO_FN_VTABLE_RVA, 8);
        log_raw(" does not hold its call\n");
        return 0;
    }
    g_evo.make_string = (void **(*)(void **, const char *, int))(void *)(img + EVO_MAKE_STRING_RVA);
    g_evo.text_from = (void **(*)(void **, void **))(void *)(img + EVO_TEXT_FROM_RVA);
    g_evo.free_object = (void (*)(void *))(void *)(img + EVO_FREE_RVA);
    g_evo.list_type = (void *(*)(void))(void *)(img + EVO_LIST_TYPE_RVA);
    g_evo.alloc = (void *(*)(unsigned long long, void *))(void *)(img + EVO_ALLOC_RVA);
    g_evo.list_base = (void *(*)(void *))(void *)(img + EVO_LIST_BASE_RVA);
    g_evo.make_entry = (void **(*)(void **, int *, void **))(void *)(img + EVO_ENTRY_RVA);
    g_evo.insert = (void (*)(void *, int, void *))(void *)(img + EVO_INSERT_RVA);
    g_evo.make_row = (void **(*)(void **, void **, int, void **, void *))(void *)(img + EVO_MAKE_ROW_RVA);
    g_evo.add_row = (int (*)(void *, void *))(void *)(img + EVO_ADD_ROW_RVA);
    g_evo.insert_row = evo_game_insert_row;
    g_evo.row_count = evo_game_row_count;
    g_evo.remove_row = evo_game_remove_row;
    g_evo.row_at = evo_game_row_at;
    for (i = 0; i < 5; i++) {
        g_evo.list_vtable[i] = img + g_evo_list_vtable_rva[i];
    }
    g_evo.fn_vtable = img + EVO_FN_VTABLE_RVA;
    g_evo_img = img;
    if (!plat_hook("eventopts: the Event Options rows", img + EVO_BUILDER_RVA, (void *)evo_builder_hook, (void **)&g_evo_builder_orig)) {
        return 0;
    }
    log_begin();
    log_raw("hook: eventopts: the session leader's Event Options get a Modded cars row while the server answers event options (game+0xd78e50)\n");
    patch_event_options_invite(img);
    return 1;
}
#endif
