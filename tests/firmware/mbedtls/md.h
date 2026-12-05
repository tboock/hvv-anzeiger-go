// HMAC-SHA1 for the host tests, behind the two mbedTLS functions the firmware
// calls. On the device the firmware links the real library; this stand-in
// exists so that the host tests can run the signing code. The request table
// of the backend (internal/geofox/testdata/requests.json) checks its results.
#pragma once

#include <cstddef>
#include <cstdint>
#include <cstring>
#include <vector>

enum mbedtls_md_type_t { MBEDTLS_MD_SHA1 };
struct mbedtls_md_info_t {};

inline const mbedtls_md_info_t *mbedtls_md_info_from_type(mbedtls_md_type_t) {
  static const mbedtls_md_info_t info;
  return &info;
}

namespace hvv_host {

const size_t kSha1BlockSize = 64;
const size_t kSha1DigestSize = 20;

inline uint32_t rotate_left(uint32_t value, int bits) {
  return (value << bits) | (value >> (32 - bits));
}

// sha1 writes the SHA-1 digest of data to digest, as FIPS 180-4 defines it.
inline void sha1(const unsigned char *data, size_t size,
                 unsigned char digest[kSha1DigestSize]) {
  uint32_t state[5] = {0x67452301u, 0xEFCDAB89u, 0x98BADCFEu, 0x10325476u,
                       0xC3D2E1F0u};
  // The message is padded with a one bit, zero bits and its length in bits.
  std::vector<unsigned char> message(data, data + size);
  message.push_back(0x80);
  while (message.size() % kSha1BlockSize != kSha1BlockSize - 8) message.push_back(0);
  const uint64_t bits = static_cast<uint64_t>(size) * 8;
  for (int shift = 56; shift >= 0; shift -= 8)
    message.push_back(static_cast<unsigned char>(bits >> shift));

  for (size_t offset = 0; offset < message.size(); offset += kSha1BlockSize) {
    uint32_t words[80];
    for (int i = 0; i < 16; ++i) {
      const unsigned char *word = &message[offset + 4 * i];
      words[i] = (static_cast<uint32_t>(word[0]) << 24) |
                 (static_cast<uint32_t>(word[1]) << 16) |
                 (static_cast<uint32_t>(word[2]) << 8) |
                 static_cast<uint32_t>(word[3]);
    }
    for (int i = 16; i < 80; ++i)
      words[i] = rotate_left(words[i - 3] ^ words[i - 8] ^ words[i - 14] ^ words[i - 16], 1);

    uint32_t a = state[0], b = state[1], c = state[2], d = state[3], e = state[4];
    for (int i = 0; i < 80; ++i) {
      uint32_t mix, constant;
      if (i < 20) {
        mix = (b & c) | (~b & d);
        constant = 0x5A827999u;
      } else if (i < 40) {
        mix = b ^ c ^ d;
        constant = 0x6ED9EBA1u;
      } else if (i < 60) {
        mix = (b & c) | (b & d) | (c & d);
        constant = 0x8F1BBCDCu;
      } else {
        mix = b ^ c ^ d;
        constant = 0xCA62C1D6u;
      }
      const uint32_t next = rotate_left(a, 5) + mix + e + constant + words[i];
      e = d;
      d = c;
      c = rotate_left(b, 30);
      b = a;
      a = next;
    }
    state[0] += a;
    state[1] += b;
    state[2] += c;
    state[3] += d;
    state[4] += e;
  }
  for (int i = 0; i < 5; ++i)
    for (int j = 0; j < 4; ++j)
      digest[4 * i + j] = static_cast<unsigned char>(state[i] >> (24 - 8 * j));
}

}  // namespace hvv_host

// mbedtls_md_hmac writes the HMAC of input under key to output, as RFC 2104
// defines it, and returns 0. Only SHA-1 is supported.
inline int mbedtls_md_hmac(const mbedtls_md_info_t *info, const unsigned char *key,
                           size_t key_size, const unsigned char *input,
                           size_t input_size, unsigned char *output) {
  if (!info) return -1;
  // A key longer than a block is replaced by its digest.
  unsigned char block[hvv_host::kSha1BlockSize] = {};
  if (key_size > hvv_host::kSha1BlockSize) {
    hvv_host::sha1(key, key_size, block);
  } else if (key_size > 0) {
    std::memcpy(block, key, key_size);
  }

  std::vector<unsigned char> inner(hvv_host::kSha1BlockSize);
  std::vector<unsigned char> outer(hvv_host::kSha1BlockSize);
  for (size_t i = 0; i < hvv_host::kSha1BlockSize; ++i) {
    inner[i] = block[i] ^ 0x36;
    outer[i] = block[i] ^ 0x5C;
  }
  inner.insert(inner.end(), input, input + input_size);
  unsigned char inner_digest[hvv_host::kSha1DigestSize];
  hvv_host::sha1(inner.data(), inner.size(), inner_digest);
  outer.insert(outer.end(), inner_digest, inner_digest + hvv_host::kSha1DigestSize);
  hvv_host::sha1(outer.data(), outer.size(), output);
  return 0;
}
