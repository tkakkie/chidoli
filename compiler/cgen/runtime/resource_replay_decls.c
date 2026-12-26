static bool chd_more;
static inline uint64_t chd_opened(void);
static void chd_put_resource(uint64_t, bool);
static void chd_save_outputs(void);
static void chd_rewind_outputs(void);
static void chd_read_value(void *, const chd_value_layout *, bool);
