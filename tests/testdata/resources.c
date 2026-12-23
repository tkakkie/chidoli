// Functions for the resource tests of rule 15.5 ("Resources (26)") in
// resources_test.go, given with --link.
// Each open resource lives in a fixed table and is checked on every lend,
// change and close as 27.3 allows: a pointer must name a slot that is open now.
// A closed slot is reused, so a pointer to it passes once that slot is open
// again; the close log shows a wrong close (wrong order, missing or extra).
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

#define RES_CAP 64

struct Token {
    int64_t id;
    int64_t value;
    int64_t open;
};

struct res_Token {
    int64_t id;
    int64_t value;
    int64_t open;
};

static struct Token res_table[RES_CAP];
static struct res_Token res_mod_table[RES_CAP];
static int64_t res_open_now = 0;
static int64_t res_log = 0;

static void res_fail(const char *where, const char *why) {
    fprintf(stderr, "resources.c: %s: %s\n", where, why);
    abort();
}

static void res_log_close(int64_t id) {
    if (id < 0 || id > 9) {
        res_fail("close", "id out of range 0..9 for decimal log");
    }
    if (res_log > (INT64_MAX - id) / 10) {
        res_fail("close", "decimal log overflow");
    }
    res_log = res_log * 10 + id;
}

static void res_check_token(const struct Token *h, const char *where) {
    if (h == NULL) {
        res_fail(where, "null resource pointer");
    }
    for (int i = 0; i < RES_CAP; i++) {
        if (h == &res_table[i]) {
            if (!res_table[i].open) {
                res_fail(where, "resource is already closed");
            }
            return;
        }
    }
    res_fail(where, "resource pointer is not from the table");
}

static void res_check_mod_token(const struct res_Token *h, const char *where) {
    if (h == NULL) {
        res_fail(where, "null module resource pointer");
    }
    for (int i = 0; i < RES_CAP; i++) {
        if (h == &res_mod_table[i]) {
            if (!res_mod_table[i].open) {
                res_fail(where, "module resource is already closed");
            }
            return;
        }
    }
    res_fail(where, "module resource pointer is not from the table");
}

struct Token *res_open(int64_t id) {
    if (id < 0) {
        return NULL;
    }
    for (int i = 0; i < RES_CAP; i++) {
        if (!res_table[i].open) {
            res_table[i].id = id;
            res_table[i].value = id;
            res_table[i].open = 1;
            res_open_now++;
            return &res_table[i];
        }
    }
    res_fail("res_open", "table full");
    return NULL;
}

int64_t res_read(const struct Token *h) {
    res_check_token(h, "res_read");
    return h->value;
}

void res_add(struct Token *h, int64_t delta) {
    res_check_token(h, "res_add");
    res_table[h - res_table].value += delta;
}

void res_close(struct Token *h) {
    res_check_token(h, "res_close");
    int64_t idx = h - res_table;
    int64_t id = res_table[idx].id;
    res_table[idx].open = 0;
    res_table[idx].value = 0;
    res_open_now--;
    res_log_close(id);
}

int64_t res_pair(const struct Token *a, const struct Token *b) {
    res_check_token(a, "res_pair(a)");
    res_check_token(b, "res_pair(b)");
    return a->value * 100 + b->value;
}

int64_t res_open_count(void) {
    return res_open_now;
}

int64_t res_close_log(void) {
    return res_log;
}

struct res_Token *res_mod_open(int64_t id) {
    if (id < 0) {
        return NULL;
    }
    for (int i = 0; i < RES_CAP; i++) {
        if (!res_mod_table[i].open) {
            res_mod_table[i].id = id;
            res_mod_table[i].value = id;
            res_mod_table[i].open = 1;
            res_open_now++;
            return &res_mod_table[i];
        }
    }
    res_fail("res_mod_open", "table full");
    return NULL;
}

int64_t res_mod_read(const struct res_Token *h) {
    res_check_mod_token(h, "res_mod_read");
    return h->value;
}

void res_mod_add(struct res_Token *h, int64_t delta) {
    res_check_mod_token(h, "res_mod_add");
    res_mod_table[h - res_mod_table].value += delta;
}

void res_mod_close(struct res_Token *h) {
    res_check_mod_token(h, "res_mod_close");
    int64_t idx = h - res_mod_table;
    int64_t id = res_mod_table[idx].id;
    res_mod_table[idx].open = 0;
    res_mod_table[idx].value = 0;
    res_open_now--;
    res_log_close(id);
}
