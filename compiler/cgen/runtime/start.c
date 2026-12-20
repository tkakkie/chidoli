
#line 1 "<chidoli runtime>"

#if !CHD_ASAN
static _Atomic uintptr_t chd_guard_low, chd_guard_high;
static alignas(max_align_t) unsigned char chd_altstack[64 * 1024];

static void chd_signal_handler(int chd_sig, siginfo_t *chd_info, void *chd_context) {
    (void)chd_sig;
    (void)chd_context;
    uintptr_t chd_address = (uintptr_t)chd_info->si_addr;
    uintptr_t chd_region_start = atomic_load_explicit(&chd_region_low, memory_order_relaxed);
    uintptr_t chd_region_end = atomic_load_explicit(&chd_region_high, memory_order_relaxed);
    if (chd_region_start <= chd_address && chd_address < chd_region_end) _exit(104);
    uintptr_t chd_low = atomic_load_explicit(&chd_guard_low, memory_order_relaxed);
    uintptr_t chd_high = atomic_load_explicit(&chd_guard_high, memory_order_relaxed);
    ssize_t chd_written;
    if (chd_low <= chd_address && chd_address < chd_high) {
        static const char chd_message[] = "internal error: stack overflow\n";
        chd_written = write(STDERR_FILENO, chd_message, sizeof chd_message - 1);
    } else {
        static const char chd_message[] = "internal error: unexpected signal\n";
        chd_written = write(STDERR_FILENO, chd_message, sizeof chd_message - 1);
    }
    // The diagnostic is best effort. Exit even if the write fails.
    (void)chd_written;
    _exit(3);
}

static void chd_setup_handler(void) {
    stack_t chd_alternate = {.ss_sp = chd_altstack, .ss_size = sizeof chd_altstack};
    struct sigaction chd_action = {0};
    chd_action.sa_sigaction = chd_signal_handler;
    chd_action.sa_flags = SA_SIGINFO | SA_ONSTACK;
    if (sigemptyset(&chd_action.sa_mask) != 0 || sigaltstack(&chd_alternate, NULL) != 0 ||
        sigaction(SIGSEGV, &chd_action, NULL) != 0 || sigaction(SIGBUS, &chd_action, NULL) != 0)
        chd_fail("internal error: could not install stack signal handler\n");
}
#endif

static void *chd_start(void *chd_unused) {
    (void)chd_unused;
#if !CHD_ASAN
    chd_setup_handler();
#endif
    chd_init_globals();
    chd_used = CHD_MAIN_COST;
    chdu_main();
