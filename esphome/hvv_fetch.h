#pragma once

// GeofoxFetcher sends the departure request to Geofox in a FreeRTOS task of
// its own, so that the main loop keeps drawing and polling the touchscreen
// while DNS, TLS and the network take their time. ESPHome's http_request
// actions block the main loop instead, and its client cannot be called from
// another task. This header needs ESP-IDF and is not part of the host tests.

#include <atomic>
#include <cstddef>
#include <cstdint>
#include <string>
#include <utility>

#include "esp_crt_bundle.h"
#include "esp_http_client.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"

#if !CONFIG_MBEDTLS_CERTIFICATE_BUNDLE
#error "The Geofox request verifies the server with the ESP-IDF certificate bundle; keep http_request with verify_ssl: true."
#endif

namespace hvv {

class GeofoxFetcher {
 public:
  // The largest response the board accepts, as max_response_buffer_size did.
  static constexpr size_t kMaxResponse = 32768;

  // busy reports whether a request runs or its result waits for take.
  bool busy() const { return state_.load(std::memory_order_acquire) != kIdle; }

  // start sends the request body with the authentication headers in a new
  // task. It returns false if a request is still busy or the task could not
  // be created. Only the main loop calls start and take.
  bool start(std::string body, std::string user, std::string signature) {
    if (busy()) return false;
    body_ = std::move(body);
    user_ = std::move(user);
    signature_ = std::move(signature);
    status_ = -1;
    response_.clear();
    overflow_ = false;
    stack_left_ = 0;
    state_.store(kRunning, std::memory_order_release);
    // Core 0 runs the network stack; the main loop runs on core 1.
    if (xTaskCreatePinnedToCore(&GeofoxFetcher::run, "hvv_geofox", kStack, this, 1, nullptr,
                                0) != pdPASS) {
      state_.store(kIdle, std::memory_order_release);
      return false;
    }
    return true;
  }

  // take hands over the result of a finished request once: the HTTP status,
  // or -1 if the request failed before or while the response arrived, the
  // response body, whether the response exceeded kMaxResponse, and how many
  // bytes of its stack the task never used.
  bool take(int &status, std::string &response, bool &overflow, uint32_t &stack_left) {
    if (state_.load(std::memory_order_acquire) != kDone) return false;
    status = status_;
    response = std::move(response_);
    overflow = overflow_;
    stack_left = stack_left_;
    state_.store(kIdle, std::memory_order_release);
    return true;
  }

 private:
  enum State : int { kIdle, kRunning, kDone };
  // TLS needs most of the stack; the task holds it only during a request.
  static constexpr uint32_t kStack = 10240;

  static void run(void *arg) {
    auto *self = static_cast<GeofoxFetcher *>(arg);
    self->perform();
    self->stack_left_ = uxTaskGetStackHighWaterMark(nullptr) * sizeof(StackType_t);
    self->state_.store(kDone, std::memory_order_release);
    vTaskDelete(nullptr);
  }

  // perform runs in the task. It uses the settings the http_request action
  // had: certificate bundle, no redirects, a timeout of 12 s and buffers of
  // 1024 bytes.
  void perform() {
    esp_http_client_config_t config = {};
    config.url = "https://gti.geofox.de/gti/public/departureList";
    config.method = HTTP_METHOD_POST;
    config.timeout_ms = 12000;
    config.disable_auto_redirect = true;
    config.crt_bundle_attach = esp_crt_bundle_attach;
    config.user_agent = "hvv-anzeiger-esp32/1.0";
    config.buffer_size = 1024;
    config.buffer_size_tx = 1024;
    esp_http_client_handle_t client = esp_http_client_init(&config);
    if (client == nullptr) return;
    esp_http_client_set_header(client, "Accept", "application/json");
    esp_http_client_set_header(client, "Content-Type", "application/json;charset=UTF-8");
    esp_http_client_set_header(client, "geofox-auth-type", "HmacSHA1");
    esp_http_client_set_header(client, "geofox-auth-user", user_.c_str());
    esp_http_client_set_header(client, "geofox-auth-signature", signature_.c_str());
    esp_http_client_set_header(client, "X-Platform", "mobile");
    if (esp_http_client_open(client, body_.size()) == ESP_OK && write_body(client) &&
        esp_http_client_fetch_headers(client) >= 0) {
      // One byte more than allowed tells an oversized response apart.
      response_.assign(kMaxResponse + 1, '\0');
      const int read = esp_http_client_read_response(client, &response_[0], response_.size());
      if (read >= 0) {
        response_.resize(read);
        overflow_ = response_.size() > kMaxResponse;
        // A response that ended early counts as a failed request.
        if (overflow_ || esp_http_client_is_complete_data_received(client))
          status_ = esp_http_client_get_status_code(client);
      }
      if (status_ < 0) response_.clear();
    }
    esp_http_client_close(client);
    esp_http_client_cleanup(client);
  }

  bool write_body(esp_http_client_handle_t client) {
    for (size_t written = 0; written < body_.size();) {
      const int n = esp_http_client_write(client, body_.data() + written, body_.size() - written);
      if (n <= 0) return false;
      written += n;
    }
    return true;
  }

  // The main loop writes the inputs and reads the results only while the
  // state says the task does not run.
  std::atomic<int> state_{kIdle};
  std::string body_, user_, signature_, response_;
  int status_ = -1;
  bool overflow_ = false;
  uint32_t stack_left_ = 0;
};

inline GeofoxFetcher geofox_fetcher;

}  // namespace hvv
