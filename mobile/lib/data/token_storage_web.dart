import 'dart:js_interop';

import 'token_storage.dart';

/// The browser's `localStorage`, reached through JS interop.
@JS('window.localStorage')
external _WebStorage get _localStorage;

extension type _WebStorage._(JSObject _) implements JSObject {
  external String? getItem(String key);
  external void setItem(String key, String value);
  external void removeItem(String key);
}

/// Web storage.
///
/// `flutter_secure_storage` is deliberately not used here. Its web backend
/// encrypts values with the Web Crypto API, and `crypto.subtle` exists only in
/// a secure context — HTTPS or `localhost`. The review build is served over
/// plain HTTP on a LAN address so it can be opened on a phone, where
/// `crypto.subtle` is undefined and every write throws. That failure is silent
/// from the user's side: the sign-in request succeeds, the token cannot be
/// stored, and the app sits on the login screen.
///
/// Storing a token in `localStorage` is weaker — any script on the origin can
/// read it. The web build is a design-review surface, not a wallet, and the
/// production targets are iOS and Android where the keystore is used.
class _WebTokenStorage implements TokenStorage {
  const _WebTokenStorage();

  @override
  Future<String?> read(String key) async {
    try {
      return _localStorage.getItem(key);
    } catch (_) {
      // Private browsing and some embedded webviews refuse storage outright.
      // Losing the session is better than failing to start.
      return null;
    }
  }

  @override
  Future<void> write(String key, String value) async {
    try {
      _localStorage.setItem(key, value);
    } catch (_) {
      // Quota exceeded, or storage disabled.
    }
  }

  @override
  Future<void> delete(String key) async {
    try {
      _localStorage.removeItem(key);
    } catch (_) {
      // Nothing to do: the value is unreachable either way.
    }
  }
}

/// Builds browser-backed storage.
TokenStorage createTokenStorage() => const _WebTokenStorage();
