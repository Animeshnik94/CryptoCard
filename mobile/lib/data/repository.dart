import 'api_client.dart';
import 'models.dart';

/// The API surface, one method per endpoint.
///
/// Screens call this, never [ApiClient] directly, so the wire format stays in
/// one place and a change to an endpoint touches exactly one line.
class CryptoCardRepository {
  const CryptoCardRepository(this._api);

  final ApiClient _api;

  // -------------------------------------------------------------------------
  // Auth
  // -------------------------------------------------------------------------

  Future<AuthSession> register({
    required String email,
    required String password,
    String? firstName,
    String? lastName,
    String? country,
  }) async {
    final json = await _api.post(
      '/v1/auth/register',
      skipAuth: true,
      body: {
        'email': email,
        'password': password,
        if (firstName != null && firstName.isNotEmpty) 'first_name': firstName,
        if (lastName != null && lastName.isNotEmpty) 'last_name': lastName,
        if (country != null && country.isNotEmpty) 'country': country,
      },
    );

    return _persist(AuthSession.fromJson(json));
  }

  Future<AuthSession> login({
    required String email,
    required String password,
  }) async {
    final json = await _api.post(
      '/v1/auth/login',
      skipAuth: true,
      body: {'email': email, 'password': password},
    );

    return _persist(AuthSession.fromJson(json));
  }

  Future<void> logout({bool allDevices = false}) async {
    final refresh = await _api.tokens.readRefresh();

    if (refresh != null) {
      try {
        await _api.post(
          '/v1/auth/logout',
          body: {'refresh_token': refresh, 'all_devices': allDevices},
        );
      } on ApiException {
        // The server may already consider the session gone. The local state
        // must still be cleared, so this is not worth surfacing.
      }
    }

    await _api.tokens.clear();
  }

  /// Stores the tokens that came with a fresh session.
  Future<AuthSession> _persist(AuthSession session) async {
    await _api.tokens.save(
      access: session.accessToken,
      refresh: session.refreshToken,
    );
    return session;
  }

  /// True when a session is already on disk, so the app can skip sign-in.
  Future<bool> hasStoredSession() async {
    return await _api.tokens.readRefresh() != null;
  }

  // -------------------------------------------------------------------------
  // Profile
  // -------------------------------------------------------------------------

  Future<User> me() async => User.fromJson(await _api.get('/v1/me'));

  Future<Profile> updateProfile({
    String? firstName,
    String? lastName,
    String? displayCurrency,
  }) async {
    final json = await _api.patch('/v1/me', body: {
      if (firstName != null) 'first_name': firstName,
      if (lastName != null) 'last_name': lastName,
      if (displayCurrency != null) 'display_currency': displayCurrency,
    });
    return Profile.fromJson(json);
  }

  /// The account's own security trail: sign-ins, card reveals, freezes.
  ///
  /// Showing this to the user is the cheapest fraud control there is — they
  /// recognise a session they did not start far faster than any heuristic.
  Future<List<AuditEntry>> securityLog({int limit = 30}) async {
    final json = await _api.get('/v1/me/security-log', query: {'limit': limit});
    final items = json['items'] as List<dynamic>? ?? const [];
    return items
        .map((e) => AuditEntry.fromJson(e as Map<String, dynamic>))
        .toList();
  }

  // -------------------------------------------------------------------------
  // Wallets
  // -------------------------------------------------------------------------

  Future<Portfolio> portfolio() async {
    return Portfolio.fromJson(await _api.get('/v1/wallets'));
  }

  // -------------------------------------------------------------------------
  // Cards
  // -------------------------------------------------------------------------

  Future<List<PaymentCard>> cards() async {
    final json = await _api.get('/v1/cards');
    final items = json['items'] as List<dynamic>? ?? const [];
    return items
        .map((e) => PaymentCard.fromJson(e as Map<String, dynamic>))
        .toList();
  }

  Future<PaymentCard> issueCard({
    String settlementCurrency = 'EUR',
    bool isVirtual = true,
    required String idempotencyKey,
  }) async {
    final json = await _api.post(
      '/v1/cards',
      idempotencyKey: idempotencyKey,
      body: {'settlement_currency': settlementCurrency, 'is_virtual': isVirtual},
    );
    return PaymentCard.fromJson(json);
  }

  /// Fetches the full card number for a one-time reveal.
  ///
  /// The result is deliberately not cached anywhere: it is shown, then
  /// dropped. Every call is audited server-side.
  Future<CardSecrets> revealCard(String cardId) async {
    return CardSecrets.fromJson(await _api.post('/v1/cards/$cardId/details'));
  }

  Future<PaymentCard> freezeCard(String cardId) async {
    return PaymentCard.fromJson(await _api.post('/v1/cards/$cardId/freeze'));
  }

  Future<PaymentCard> unfreezeCard(String cardId) async {
    return PaymentCard.fromJson(await _api.post('/v1/cards/$cardId/unfreeze'));
  }

  Future<PaymentCard> updateLimits(
    String cardId, {
    String? daily,
    String? monthly,
    String? perTransaction,
  }) async {
    final json = await _api.patch('/v1/cards/$cardId/limits', body: {
      if (daily != null) 'daily': daily,
      if (monthly != null) 'monthly': monthly,
      if (perTransaction != null) 'per_transaction': perTransaction,
    });
    return PaymentCard.fromJson(json);
  }

  Future<void> terminateCard(String cardId) async {
    await _api.delete('/v1/cards/$cardId');
  }

  // -------------------------------------------------------------------------
  // Deposits
  // -------------------------------------------------------------------------

  Future<DepositAddress> depositAddress({
    required String asset,
    required String network,
  }) async {
    final json = await _api.post(
      '/v1/deposits/address',
      body: {'asset': asset, 'network': network},
    );
    return DepositAddress.fromJson(json);
  }

  Future<List<Deposit>> deposits() async {
    final json = await _api.get('/v1/deposits');
    final items = json['items'] as List<dynamic>? ?? const [];
    return items.map((e) => Deposit.fromJson(e as Map<String, dynamic>)).toList();
  }

  /// Development only: simulates an inbound transfer so the deposit flow can
  /// be exercised without moving anything on a chain.
  Future<Deposit> simulateDeposit({
    required String asset,
    required String network,
    required String amount,
    bool confirmed = true,
  }) async {
    final json = await _api.post('/v1/sandbox/deposits', body: {
      'asset': asset,
      'network': network,
      'amount': amount,
      'confirmed': confirmed,
    });
    return Deposit.fromJson(json);
  }

  // -------------------------------------------------------------------------
  // Quotes and payments
  // -------------------------------------------------------------------------

  Future<Quote> quote({
    required String targetAmount,
    required String targetAsset,
    String kind = 'payment',
    String? preferredAsset,
  }) async {
    final json = await _api.post('/v1/quotes', body: {
      'target_amount': targetAmount,
      'target_asset': targetAsset,
      'kind': kind,
      if (preferredAsset != null) 'preferred_asset': preferredAsset,
    });
    return Quote.fromJson(json);
  }

  Future<Transaction> pay({
    required String quoteId,
    required String idempotencyKey,
    String? cardId,
    String? merchantName,
    String? merchantCity,
  }) async {
    final json = await _api.post(
      '/v1/payments',
      idempotencyKey: idempotencyKey,
      body: {
        'quote_id': quoteId,
        if (cardId != null) 'card_id': cardId,
        if (merchantName != null) 'merchant_name': merchantName,
        if (merchantCity != null) 'merchant_city': merchantCity,
      },
    );
    return Transaction.fromJson(json);
  }

  // -------------------------------------------------------------------------
  // History
  // -------------------------------------------------------------------------

  Future<TransactionPage> transactions({
    List<String> types = const [],
    int limit = 50,
    int offset = 0,
  }) async {
    final json = await _api.get('/v1/transactions', query: {
      'limit': limit,
      'offset': offset,
      if (types.isNotEmpty) 'type': types.join(','),
    });

    final items = json['items'] as List<dynamic>? ?? const [];
    final meta = json['_meta'] as Map<String, dynamic>? ?? const {};

    return TransactionPage(
      items: items
          .map((e) => Transaction.fromJson(e as Map<String, dynamic>))
          .toList(),
      total: meta['total'] as int? ?? items.length,
      hasMore: meta['has_more'] as bool? ?? false,
    );
  }

  Future<Transaction> transaction(String id) async {
    return Transaction.fromJson(await _api.get('/v1/transactions/$id'));
  }
}
