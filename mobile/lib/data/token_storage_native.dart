import 'package:flutter_secure_storage/flutter_secure_storage.dart';

import 'token_storage.dart';

/// Keystore-backed storage, used everywhere except the web.
class _NativeTokenStorage implements TokenStorage {
  const _NativeTokenStorage(this._storage);

  final FlutterSecureStorage _storage;

  @override
  Future<String?> read(String key) => _storage.read(key: key);

  @override
  Future<void> write(String key, String value) =>
      _storage.write(key: key, value: value);

  @override
  Future<void> delete(String key) => _storage.delete(key: key);
}

/// Builds keystore-backed storage.
TokenStorage createTokenStorage() {
  return const _NativeTokenStorage(
    FlutterSecureStorage(
      // Tokens must not survive into a restored iCloud backup on another
      // device, and must not be readable while the phone is locked.
      iOptions: IOSOptions(
        accessibility: KeychainAccessibility.first_unlock_this_device,
      ),
      aOptions: AndroidOptions(encryptedSharedPreferences: true),
    ),
  );
}
