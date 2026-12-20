#ifdef __APPLE__
    size_t chd_guard_size = (size_t)64 << 20;
#else
    long chd_page = sysconf(_SC_PAGESIZE);
    if (chd_page <= 0) chd_fail("internal error: could not read page size\n");
    size_t chd_guard_size = (size_t)chd_page;
#endif

#if defined(__APPLE__) && !CHD_ASAN
    size_t chd_total = (size_t)328 << 20;
    if (pthread_get_stacksize_np(pthread_self()) != chd_total)
        chd_fail("internal error: unexpected main stack size\n");
    uintptr_t chd_top_address = (uintptr_t)pthread_get_stackaddr_np(pthread_self());
    char *chd_mapping = (char *)(chd_top_address - chd_total);
    if (mprotect(chd_mapping, chd_guard_size, PROT_NONE) != 0)
        chd_fail("internal error: could not protect program stack\n");
#else
#if CHD_ASAN
    size_t chd_stack_size = (size_t)8 << 30;
#else
    size_t chd_stack_size = (size_t)264 << 20;
#endif
    size_t chd_mapping_size = chd_guard_size + chd_stack_size;
    char *chd_mapping = mmap(NULL, chd_mapping_size, PROT_NONE, MAP_PRIVATE | MAP_ANON, -1, 0);
    if (chd_mapping == MAP_FAILED ||
        mprotect(chd_mapping + chd_guard_size, chd_stack_size, PROT_READ | PROT_WRITE) != 0)
        chd_fail("internal error: could not allocate program stack\n");
#endif

#if !CHD_ASAN
    if (!atomic_is_lock_free(&chd_guard_low) || !atomic_is_lock_free(&chd_guard_high) ||
        !atomic_is_lock_free(&chd_region_low) || !atomic_is_lock_free(&chd_region_high))
        chd_fail("internal error: signal address atomics are not lock-free\n");
    atomic_store_explicit(&chd_guard_low, (uintptr_t)chd_mapping, memory_order_relaxed);
    atomic_store_explicit(&chd_guard_high, (uintptr_t)(chd_mapping + chd_guard_size), memory_order_relaxed);
#endif

#if defined(__APPLE__) && !CHD_ASAN
    chd_start(NULL);
#else
    pthread_t chd_thread;
    pthread_attr_t chd_attr;
    if (pthread_attr_init(&chd_attr) != 0 ||
        pthread_attr_setstack(&chd_attr, chd_mapping + chd_guard_size, chd_stack_size) != 0 ||
        pthread_create(&chd_thread, &chd_attr, chd_start, NULL) != 0)
        chd_fail("internal error: could not start program thread\n");
    int chd_destroyed = pthread_attr_destroy(&chd_attr);
    (void)chd_destroyed;
    if (pthread_join(chd_thread, NULL) != 0)
        chd_fail("internal error: could not join program thread\n");
    int chd_unmapped = munmap(chd_mapping, chd_mapping_size);
    (void)chd_unmapped;
#endif
    return 0;
}
