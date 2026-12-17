// Functions for the tests of rule 15.8 in replay_test.go, given with --link.
// No single function of the C library takes and gives the limits of these
// types of 10.9 with exactly their C types on all platforms of 1.3. Each
// function gives the value at the other end of the range of its type, so that
// every limit passes as an argument and comes back as a result.
#include <stdbool.h>
#include <stdint.h>

int8_t test_flip_i8(int8_t x);
int16_t test_flip_i16(int16_t x);
int32_t test_flip_i32(int32_t x);
int64_t test_flip_i64(int64_t x);
uint8_t test_flip_u8(uint8_t x);
uint16_t test_flip_u16(uint16_t x);
uint32_t test_flip_u32(uint32_t x);
uint64_t test_flip_u64(uint64_t x);
bool test_flip_bool(bool x);

// -1 - x maps the least value to the greatest and back, without overflow.
int8_t test_flip_i8(int8_t x) { return (int8_t)(-1 - x); }
int16_t test_flip_i16(int16_t x) { return (int16_t)(-1 - x); }
int32_t test_flip_i32(int32_t x) { return -1 - x; }
int64_t test_flip_i64(int64_t x) { return -1 - x; }

uint8_t test_flip_u8(uint8_t x) { return (uint8_t)(UINT8_MAX - x); }
uint16_t test_flip_u16(uint16_t x) { return (uint16_t)(UINT16_MAX - x); }
uint32_t test_flip_u32(uint32_t x) { return UINT32_MAX - x; }
uint64_t test_flip_u64(uint64_t x) { return UINT64_MAX - x; }

bool test_flip_bool(bool x) { return !x; }
