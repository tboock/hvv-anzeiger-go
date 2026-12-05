// Base64 encoding for the host tests, behind the mbedTLS function the
// firmware calls. See md.h.
#pragma once

#include <cstddef>

// mbedtls_base64_encode writes the Base64 form of source to target, followed
// by a terminating zero, sets *written to the number of characters without
// that zero and returns 0. As in mbedTLS, a target that cannot hold the text
// and the zero is an error: *written is then the size needed, and the result
// is MBEDTLS_ERR_BASE64_BUFFER_TOO_SMALL.
inline int mbedtls_base64_encode(unsigned char *target, size_t target_size,
                                 size_t *written, const unsigned char *source,
                                 size_t source_size) {
  static const char alphabet[] =
      "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
  const int buffer_too_small = -0x002A;

  const size_t size = (source_size + 2) / 3 * 4;
  if (target_size < size + 1) {
    *written = size + 1;
    return buffer_too_small;
  }
  size_t out = 0;
  for (size_t in = 0; in < source_size; in += 3) {
    const size_t left = source_size - in;
    const unsigned first = source[in];
    const unsigned second = left > 1 ? source[in + 1] : 0;
    const unsigned third = left > 2 ? source[in + 2] : 0;
    target[out++] = alphabet[first >> 2];
    target[out++] = alphabet[((first & 0x03) << 4) | (second >> 4)];
    target[out++] = left > 1 ? alphabet[((second & 0x0F) << 2) | (third >> 6)] : '=';
    target[out++] = left > 2 ? alphabet[third & 0x3F] : '=';
  }
  target[out] = 0;
  *written = out;
  return 0;
}
