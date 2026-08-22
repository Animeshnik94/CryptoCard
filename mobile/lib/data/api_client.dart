import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';
import 'models.dart';
import 'token_storage.dart';

/// An error the API returned, carrying the server's stable code.
///
/// The UI switches on [code], never on the message — the message is wording
/// that may be reworded or translated, the code is a contract.
class ApiException implements Exception {
  const ApiException({
    required this.code,
    required this.message,
    this.statusCode,
    this.violations = const [],
  });

  final String code;
  final String message;
  final int? statusCode;
  final List<FieldViolation> violations;

  /// True when retrying might succeed: a timeout, a dropped connection, a
  /// temporary server fault. A validation failure is not retryable.
  bool get isRetryable =>
      code == 'network_error' ||
      code == 'timeout' ||
      code == 'service_unavailable' ||
      (statusCode != null && statusCode! >= 500);

  bool get isAuthFailure =>
      code == 'unauthorized' ||
      code == 'token_expired' ||
      code == 'token_invalid' ||
      code == 'token_reused';

  @override
  String toString() => 'ApiException($code): $message';
}

class FieldViolation {
  const FieldViolation({
    required this.field,
    required this.rule,
    required this.message,
  });

  factory FieldViolation.fromJson(Map<String, dynamic> json) {
    return FieldViolation(
      field: json['field'] as String? ?? '',
      rule: json['rule'] as String? ?? '',
      message: json['message'] as String? ?? '',
    );
  }

  final String field;
  final String rule;
  final String message;
}

/// Persists the session.
///
/// The backing store is chosen per platform by [createTokenStorage]: the OS
/// keystore on mobile, `localStorage` on the web. See `token_storage.dart` for
/// why the web cannot use the keystore-backed plugin.
class TokenStore {
  TokenStore([TokenStorage? storage])
      : _storage = storage ?? createTokenStorage();

  final TokenStorage _storage;

  static const _accessKey = 'cryptocard.access_token';
  static const _refreshKey = 'cryptocard.refresh_token';

  String? _cachedAccess;

  /// Kept in memory as well as on disk: the auth interceptor runs on every
  /// request and a Keychain read per call is needless latency.
  String? get cachedAccessToken => _cachedAccess;

  Future<String?> readAccess() async {
    _cachedAccess ??= await _storage.read(_accessKey);
    return _cachedAccess;
  }

  Future<String?> readRefresh() => _storage.read(_refreshKey);

  Future<void> save({required String access, required String refresh}) async {
    _cachedAccess = access;
    await _storage.write(_accessKey, access);
    await _storage.write(_refreshKey, refresh);
  }

  Future<void> clear() async {
    _cachedAccess = null;
    await _storage.delete(_accessKey);
    await _storage.delete(_refreshKey);
  }
}

/// The HTTP client.
///
/// Two behaviours live in here rather than at the call sites, because putting
/// them anywhere else means every screen reimplements them:
///
///   * **Token refresh.** A 401 triggers one refresh and one retry,
///     transparently. Concurrent 401s share a single refresh rather than
///     firing one per in-flight request and revoking each other's tokens.
///   * **Error translation.** Every failure becomes an [ApiException] with the
///     server's code, so no widget ever inspects a status code.
class ApiClient {
  ApiClient({required String baseUrl, TokenStore? tokenStore})
      : tokens = tokenStore ?? TokenStore(),
        _dio = Dio(
          BaseOptions(
            baseUrl: baseUrl,
            connectTimeout: const Duration(seconds: 10),
            receiveTimeout: const Duration(seconds: 20),
            sendTimeout: const Duration(seconds: 20),
            headers: {'Content-Type': 'application/json'},
            // Non-2xx is handled by the error interceptor, not by throwing
            // on a status the caller may legitimately expect.
            validateStatus: (status) => status != null && status < 500,
          ),
        ) {
    _dio.interceptors.add(
      InterceptorsWrapper(
        onRequest: _onRequest,
        onResponse: _onResponse,
        onError: _onError,
      ),
    );

    if (kDebugMode) {
      _dio.interceptors.add(
        LogInterceptor(
          request: false,
          requestHeader: false,
          // Request bodies are never logged: they carry passwords and, on the
          // payment endpoints, amounts that have no business in a console.
          requestBody: false,
          responseHeader: false,
          responseBody: false,
          error: true,
        ),
      );
    }
  }

  final Dio _dio;
  final TokenStore tokens;

  /// Set when the session is unrecoverable, so the app can route to sign-in.
  void Function()? onSessionExpired;

  /// The in-flight refresh, shared by every request that hits a 401 while it
  /// is running.
  Future<bool>? _refreshInFlight;

  // -------------------------------------------------------------------------
  // Interceptors
  // -------------------------------------------------------------------------

  Future<void> _onRequest(
    RequestOptions options,
    RequestInterceptorHandler handler,
  ) async {
    if (options.extra['skipAuth'] != true) {
      final token = await tokens.readAccess();
      if (token != null) {
        options.headers['Authorization'] = 'Bearer $token';
      }
    }
    handler.next(options);
  }

  void _onResponse(Response<dynamic> response, ResponseInterceptorHandler handler) {
    final status = response.statusCode ?? 0;

    if (status >= 200 && status < 300) {
      handler.next(response);
      return;
    }

    // A 4xx arrives here rather than as an error because of validateStatus.
    handler.reject(
      DioException(
        requestOptions: response.requestOptions,
        response: response,
        type: DioExceptionType.badResponse,
      ),
      true,
    );
  }

  Future<void> _onError(
    DioException error,
    ErrorInterceptorHandler handler,
  ) async {
    final status = error.response?.statusCode;

    // One refresh, one retry. `_retried` stops a refreshed-but-still-401
    // response from looping.
    if (status == 401 &&
        error.requestOptions.extra['skipAuth'] != true &&
        error.requestOptions.extra['_retried'] != true) {
      final refreshed = await _refreshOnce();

      if (refreshed) {
        final options = error.requestOptions..extra['_retried'] = true;
        try {
          final response = await _dio.fetch<dynamic>(options);
          handler.resolve(response);
          return;
        } on DioException catch (retryError) {
          handler.reject(retryError);
          return;
        }
      }

      await tokens.clear();
      onSessionExpired?.call();
    }

    handler.reject(error);
  }

  /// Refreshes the session, collapsing concurrent callers onto one request.
  Future<bool> _refreshOnce() {
    return _refreshInFlight ??= _performRefresh().whenComplete(() {
      _refreshInFlight = null;
    });
  }

  Future<bool> _performRefresh() async {
    final refresh = await tokens.readRefresh();
    if (refresh == null) return false;

    try {
      final response = await _dio.post<dynamic>(
        '/v1/auth/refresh',
        data: {'refresh_token': refresh},
        options: Options(extra: {'skipAuth': true}),
      );

      final data = _unwrap(response);
      final session = AuthSession.fromJson(data);
      await tokens.save(
        access: session.accessToken,
        refresh: session.refreshToken,
      );
      return true;
    } catch (_) {
      // A failed refresh is terminal: the caller signs the user out. It is
      // also the expected outcome after the server detects token reuse.
      return false;
    }
  }

  // -------------------------------------------------------------------------
  // Requests
  // -------------------------------------------------------------------------

  Future<Map<String, dynamic>> get(
    String path, {
    Map<String, dynamic>? query,
    bool skipAuth = false,
  }) async {
    return _send(() => _dio.get<dynamic>(
          path,
          queryParameters: query,
          options: Options(extra: {'skipAuth': skipAuth}),
        ));
  }

  Future<Map<String, dynamic>> post(
    String path, {
    Object? body,
    bool skipAuth = false,
    String? idempotencyKey,
  }) async {
    return _send(() => _dio.post<dynamic>(
          path,
          data: body,
          options: Options(
            extra: {'skipAuth': skipAuth},
            headers: idempotencyKey == null
                ? null
                : {'Idempotency-Key': idempotencyKey},
          ),
        ));
  }

  Future<Map<String, dynamic>> patch(String path, {Object? body}) async {
    return _send(() => _dio.patch<dynamic>(path, data: body));
  }

  Future<Map<String, dynamic>> delete(String path) async {
    return _send(() => _dio.delete<dynamic>(path));
  }

  /// Runs a request and normalises everything that can go wrong.
  Future<Map<String, dynamic>> _send(
    Future<Response<dynamic>> Function() request,
  ) async {
    try {
      final response = await request();
      return _unwrap(response);
    } on DioException catch (error) {
      throw _translate(error);
    }
  }

  /// Pulls the payload out of the `{ "data": ..., "meta": ... }` envelope.
  Map<String, dynamic> _unwrap(Response<dynamic> response) {
    final body = response.data;

    if (body is! Map<String, dynamic>) {
      throw const ApiException(
        code: 'malformed_response',
        message: 'The server sent an unexpected response.',
      );
    }

    final data = body['data'];

    return {
      if (data is Map<String, dynamic>) ...data,
      if (data is List) 'items': data,
      if (body['meta'] != null) '_meta': body['meta'],
    };
  }

  ApiException _translate(DioException error) {
    switch (error.type) {
      case DioExceptionType.connectionTimeout:
      case DioExceptionType.sendTimeout:
      case DioExceptionType.receiveTimeout:
        return const ApiException(
          code: 'timeout',
          message: 'The request took too long. Please try again.',
        );

      case DioExceptionType.connectionError:
      case DioExceptionType.unknown:
        return const ApiException(
          code: 'network_error',
          message: 'No connection. Check your network and try again.',
        );

      case DioExceptionType.cancel:
        return const ApiException(
          code: 'cancelled',
          message: 'The request was cancelled.',
        );

      case DioExceptionType.badCertificate:
        return const ApiException(
          code: 'bad_certificate',
          message: 'The connection is not secure.',
        );

      case DioExceptionType.badResponse:
        break;

      // Anything Dio adds in a future version lands here rather than silently
      // falling through as a bad response.
      default:
        return const ApiException(
          code: 'network_error',
          message: 'The request could not be completed. Please try again.',
        );
    }

    final response = error.response;
    final body = response?.data;

    if (body is Map<String, dynamic> && body['error'] is Map) {
      final envelope = body['error'] as Map<String, dynamic>;
      return ApiException(
        code: envelope['code'] as String? ?? 'internal_error',
        message: envelope['message'] as String? ?? 'Something went wrong.',
        statusCode: response?.statusCode,
        violations: (envelope['violations'] as List<dynamic>? ?? [])
            .map((e) => FieldViolation.fromJson(e as Map<String, dynamic>))
            .toList(),
      );
    }

    return ApiException(
      code: 'internal_error',
      message: 'Something went wrong. Please try again.',
      statusCode: response?.statusCode,
    );
  }
}
