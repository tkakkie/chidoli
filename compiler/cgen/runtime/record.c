
#include <fcntl.h>
#include <sys/stat.h>
// First extra file passed by execute in compiler/cmd/chidoli/build.go.
enum { chd_record = 3 };
static void chd_begin(void) {
    int chd_flags = fcntl(chd_record, F_GETFL);
    if (chd_flags < 0) _Exit(103);
    int chd_access = chd_flags & O_ACCMODE;
    if (chd_access != O_WRONLY && chd_access != O_RDWR) _Exit(103);
    struct stat chd_stat;
    if (fstat(chd_record, &chd_stat) < 0 || !S_ISREG(chd_stat.st_mode)) _Exit(103);
    if (fcntl(chd_record, F_SETFD, FD_CLOEXEC) < 0) _Exit(103);
    chd_write(chd_record, chd_header, sizeof chd_header - 1);
}
static void chd_part(void) {
    chd_write(chd_record, chd_text, chd_len);
    chd_len = 0;
}
static int64_t chd_trace_clock(int line, int column) {
    (void)line; (void)column;
    int64_t v = chd_clock_ns();
    chd_add("clock %" PRId64 "\n", v);
    chd_part();
    return v;
}
