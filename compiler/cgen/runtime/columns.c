static inline __attribute__((unused)) int64_t chd_align_up(int64_t chd_offset, int64_t chd_align) {
    return (chd_offset + chd_align - 1) & -chd_align;
}
