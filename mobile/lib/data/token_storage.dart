import 'token_storage_native.dart'
    if (dart.library.js_interop) 'token_storage_web.dart' as impl;

/// Where the session tokens live.
///
/// The implementation differs by platform for a concrete reason, not for
/// convenience:
///
///   * **Mobile and desktop** use the OS keystore — the iOS Keychain, the
///     Android Keystore. That is the only correct place for a credential, and
///     it survives reinstall policies, backup rules and a rooted device far
///     better than a file.
///
///   * **Web** uses `localStorage`. `flutter_secure_storage`'s web backend
///     encrypts through the Web Crypto API, and browsers expose
///     `crypto.subtle` only in a *secure context* — HTTPS, or `localhost`.
///     Served over plain HTTP on a LAN address, which is exactly how this app
///     is reviewed on a phone, `crypto.subtle` is undefined and every write
///     throws. Falling back keeps the review build usable.
///
/// The web build is therefore a development and design-review surface, not a
/// place to hold real money — a token in `localStorage` is readable by any
/// script on the origin. That is an acceptable trade for a build whose entire
/// purpose is to be looked at, and it is why the production targets are iOS
/// and Android.
abstract interface class TokenStorage {
  Future<String?> read(String key);
  Future<void> write(String key, String value);
  Future<void> delete(String key);
}

/// Builds the right storage for the current platform.
TokenStorage createTokenStorage() => impl.createTokenStorage();
