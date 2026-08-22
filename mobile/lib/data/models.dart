import 'package:decimal/decimal.dart';

/// Wire models.
///
/// One rule governs this file: **every amount is parsed from a string into a
/// `Decimal`, never into a `double`.** The API sends amounts as strings for
/// exactly this reason — `double.parse('105.42')` cannot represent that value
/// and the error compounds through every sum on the screen.

/// An amount in one asset.
class Money {
  const Money({
    required this.amount,
    required this.asset,
    required this.decimals,
    required this.formatted,
  });

  factory Money.fromJson(Map<String, dynamic> json) {
    return Money(
      amount: Decimal.parse(json['amount'] as String),
      asset: json['asset'] as String,
      decimals: json['decimals'] as int? ?? 2,
      formatted: json['formatted'] as String? ?? '',
    );
  }

  final Decimal amount;
  final String asset;
  final int decimals;

  /// Server-rendered display form, e.g. "105.420000 USDC".
  final String formatted;

  bool get isPositive => amount > Decimal.zero;
  bool get isZero => amount == Decimal.zero;

  /// The number alone, at the asset's precision, without the code.
  String get display => amount.toStringAsFixed(decimals);

  /// Compact form for a list row: trims a crypto amount to four decimals so a
  /// six-decimal USDC figure does not crowd out the merchant name.
  String get compact {
    final places = decimals > 4 ? 4 : decimals;
    return '${amount.toStringAsFixed(places)} $asset';
  }

  @override
  String toString() => formatted.isNotEmpty ? formatted : '$display $asset';
}

/// A user account.
class User {
  const User({
    required this.id,
    required this.email,
    required this.status,
    required this.kycLevel,
    required this.emailVerified,
    required this.canSpend,
    this.profile,
  });

  factory User.fromJson(Map<String, dynamic> json) {
    return User(
      id: json['id'] as String,
      email: json['email'] as String,
      status: json['status'] as String,
      kycLevel: json['kyc_level'] as int? ?? 0,
      emailVerified: json['email_verified'] as bool? ?? false,
      canSpend: json['can_spend'] as bool? ?? false,
      profile: json['profile'] == null
          ? null
          : Profile.fromJson(json['profile'] as Map<String, dynamic>),
    );
  }

  final String id;
  final String email;
  final String status;
  final int kycLevel;
  final bool emailVerified;
  final bool canSpend;
  final Profile? profile;

  String get displayName {
    final name = profile?.fullName;
    if (name != null && name.isNotEmpty) return name;
    // Fall back to the local part of the address rather than showing a raw
    // email in a greeting.
    return email.split('@').first;
  }
}

class Profile {
  const Profile({
    required this.fullName,
    required this.displayCurrency,
    this.firstName,
    this.lastName,
    this.countryCode,
  });

  factory Profile.fromJson(Map<String, dynamic> json) {
    return Profile(
      fullName: json['full_name'] as String? ?? '',
      displayCurrency: json['display_currency'] as String? ?? 'EUR',
      firstName: json['first_name'] as String?,
      lastName: json['last_name'] as String?,
      countryCode: json['country_code'] as String?,
    );
  }

  final String fullName;
  final String displayCurrency;
  final String? firstName;
  final String? lastName;
  final String? countryCode;
}

/// A signed-in session.
class AuthSession {
  const AuthSession({
    required this.user,
    required this.accessToken,
    required this.refreshToken,
    required this.accessExpiresAt,
  });

  factory AuthSession.fromJson(Map<String, dynamic> json) {
    final tokens = json['tokens'] as Map<String, dynamic>;
    return AuthSession(
      user: User.fromJson(json['user'] as Map<String, dynamic>),
      accessToken: tokens['access_token'] as String,
      refreshToken: tokens['refresh_token'] as String,
      accessExpiresAt: DateTime.parse(tokens['access_expires_at'] as String),
    );
  }

  final User user;
  final String accessToken;
  final String refreshToken;
  final DateTime accessExpiresAt;
}

/// One wallet on the balance screen.
class Balance {
  const Balance({
    required this.walletId,
    required this.asset,
    required this.assetName,
    required this.isCrypto,
    required this.total,
    required this.available,
    required this.locked,
    this.valueInDisplay,
  });

  factory Balance.fromJson(Map<String, dynamic> json) {
    return Balance(
      walletId: json['wallet_id'] as String,
      asset: json['asset'] as String,
      assetName: json['asset_name'] as String? ?? json['asset'] as String,
      isCrypto: json['is_crypto'] as bool? ?? false,
      total: Money.fromJson(json['total'] as Map<String, dynamic>),
      available: Money.fromJson(json['available'] as Map<String, dynamic>),
      locked: Money.fromJson(json['locked'] as Map<String, dynamic>),
      valueInDisplay: json['value_in_display'] == null
          ? null
          : Money.fromJson(json['value_in_display'] as Map<String, dynamic>),
    );
  }

  final String walletId;
  final String asset;
  final String assetName;
  final bool isCrypto;
  final Money total;
  final Money available;
  final Money locked;

  /// Value in the user's display currency, absent when no rate was available.
  final Money? valueInDisplay;
}

/// The whole balance screen.
class Portfolio {
  const Portfolio({
    required this.displayCurrency,
    required this.totalValue,
    required this.balances,
    required this.partial,
  });

  factory Portfolio.fromJson(Map<String, dynamic> json) {
    return Portfolio(
      displayCurrency: json['display_currency'] as String? ?? 'EUR',
      totalValue: Money.fromJson(json['total_value'] as Map<String, dynamic>),
      balances: (json['balances'] as List<dynamic>? ?? [])
          .map((e) => Balance.fromJson(e as Map<String, dynamic>))
          .toList(),
      // True when a rate was missing, so the total understates the holdings.
      // The UI has to say so rather than present it as final.
      partial: json['partial'] as bool? ?? false,
    );
  }

  final String displayCurrency;
  final Money totalValue;
  final List<Balance> balances;
  final bool partial;

  List<Balance> get funded =>
      balances.where((b) => b.total.amount > Decimal.zero).toList();
}

/// An issued card.
class PaymentCard {
  const PaymentCard({
    required this.id,
    required this.maskedNumber,
    required this.lastFour,
    required this.brand,
    required this.expiry,
    required this.cardholderName,
    required this.settlementCurrency,
    required this.status,
    required this.isFrozen,
    required this.applePayAdded,
    required this.limits,
    required this.createdAt,
  });

  factory PaymentCard.fromJson(Map<String, dynamic> json) {
    return PaymentCard(
      id: json['id'] as String,
      maskedNumber: json['masked_number'] as String? ?? '',
      lastFour: json['last_four'] as String,
      brand: json['brand'] as String? ?? 'visa',
      expiry: json['expiry'] as String? ?? '',
      cardholderName: json['cardholder_name'] as String? ?? '',
      settlementCurrency: json['settlement_currency'] as String? ?? 'EUR',
      status: json['status'] as String,
      isFrozen: json['is_frozen'] as bool? ?? false,
      applePayAdded: json['apple_pay_added'] as bool? ?? false,
      limits: CardLimits.fromJson(
          json['limits'] as Map<String, dynamic>? ?? const {}),
      createdAt: DateTime.parse(json['created_at'] as String),
    );
  }

  final String id;
  final String maskedNumber;
  final String lastFour;
  final String brand;
  final String expiry;
  final String cardholderName;
  final String settlementCurrency;
  final String status;
  final bool isFrozen;
  final bool applePayAdded;
  final CardLimits limits;
  final DateTime createdAt;

  bool get isActive => status == 'active';
  bool get isTerminated => status == 'terminated';
  String get brandLabel => brand.toUpperCase();
}

class CardLimits {
  const CardLimits({this.perTransaction, this.daily, this.monthly});

  factory CardLimits.fromJson(Map<String, dynamic> json) {
    Money? parse(String key) {
      final raw = json[key];
      return raw == null ? null : Money.fromJson(raw as Map<String, dynamic>);
    }

    return CardLimits(
      perTransaction: parse('per_transaction'),
      daily: parse('daily'),
      monthly: parse('monthly'),
    );
  }

  final Money? perTransaction;
  final Money? daily;
  final Money? monthly;
}

/// The full card number, held only for the duration of a reveal.
class CardSecrets {
  const CardSecrets({
    required this.pan,
    required this.cvv,
    required this.expiry,
    required this.cardholder,
    required this.expiresAt,
  });

  factory CardSecrets.fromJson(Map<String, dynamic> json) {
    return CardSecrets(
      pan: json['pan'] as String,
      cvv: json['cvv'] as String,
      expiry: json['expiry'] as String,
      cardholder: json['cardholder_name'] as String? ?? '',
      expiresAt: DateTime.parse(json['expires_at'] as String),
    );
  }

  final String pan;
  final String cvv;
  final String expiry;
  final String cardholder;

  /// When the client must stop showing these.
  final DateTime expiresAt;

  /// PAN split into groups of four, as embossed.
  String get groupedPan {
    final buffer = StringBuffer();
    for (var i = 0; i < pan.length; i++) {
      if (i > 0 && i % 4 == 0) buffer.write(' ');
      buffer.write(pan[i]);
    }
    return buffer.toString();
  }
}

/// A history entry.
class Transaction {
  const Transaction({
    required this.id,
    required this.type,
    required this.status,
    required this.direction,
    required this.sourceAmount,
    required this.targetAmount,
    required this.feeTotal,
    required this.createdAt,
    this.merchantName,
    this.merchantCity,
    this.fees = const [],
  });

  factory Transaction.fromJson(Map<String, dynamic> json) {
    final merchant = json['merchant'] as Map<String, dynamic>?;
    return Transaction(
      id: json['id'] as String,
      type: json['type'] as String,
      status: json['status'] as String,
      direction: json['direction'] as String,
      sourceAmount:
          Money.fromJson(json['source_amount'] as Map<String, dynamic>),
      targetAmount:
          Money.fromJson(json['target_amount'] as Map<String, dynamic>),
      feeTotal: Money.fromJson(json['fee_total'] as Map<String, dynamic>),
      createdAt: DateTime.parse(json['created_at'] as String),
      merchantName: merchant?['name'] as String?,
      merchantCity: merchant?['city'] as String?,
      fees: (json['fees'] as List<dynamic>? ?? [])
          .map((e) => FeeLine.fromJson(e as Map<String, dynamic>))
          .toList(),
    );
  }

  final String id;
  final String type;
  final String status;
  final String direction;
  final Money sourceAmount;
  final Money targetAmount;
  final Money feeTotal;
  final DateTime createdAt;
  final String? merchantName;
  final String? merchantCity;
  final List<FeeLine> fees;

  bool get isIncoming => direction == 'in';
  bool get isDeclined => status == 'declined';
  bool get isPending => status == 'pending' || status == 'authorized';

  /// What the row shows as its title.
  String get title {
    if (merchantName != null && merchantName!.isNotEmpty) return merchantName!;
    return switch (type) {
      'deposit' => 'Deposit ${sourceAmount.asset}',
      'conversion' => '${sourceAmount.asset} → ${targetAmount.asset}',
      'withdrawal' => 'Withdrawal',
      'card_refund' => 'Refund',
      'fee' => 'Fee',
      _ => 'Transaction',
    };
  }

  /// The signed amount, in the asset that actually left or entered the user's
  /// holdings.
  String get signedAmount {
    final money = isIncoming ? targetAmount : sourceAmount;
    final sign = isIncoming ? '+' : '-';
    return '$sign${money.compact}';
  }
}

class FeeLine {
  const FeeLine({
    required this.kind,
    required this.amount,
    required this.description,
    this.ratePercent,
  });

  factory FeeLine.fromJson(Map<String, dynamic> json) {
    return FeeLine(
      kind: json['kind'] as String,
      amount: Money.fromJson(json['amount'] as Map<String, dynamic>),
      description: json['description'] as String? ?? '',
      ratePercent: json['rate_percent'] as String?,
    );
  }

  final String kind;
  final Money amount;
  final String description;
  final String? ratePercent;
}

/// A page of history.
class TransactionPage {
  const TransactionPage({
    required this.items,
    required this.total,
    required this.hasMore,
  });

  final List<Transaction> items;
  final int total;
  final bool hasMore;
}

/// One entry in the account's security trail.
class AuditEntry {
  const AuditEntry({
    required this.action,
    required this.createdAt,
    this.ipAddress,
  });

  factory AuditEntry.fromJson(Map<String, dynamic> json) {
    return AuditEntry(
      action: json['action'] as String? ?? '',
      createdAt: DateTime.parse(json['created_at'] as String),
      ipAddress: json['ip_address'] as String?,
    );
  }

  final String action;
  final DateTime createdAt;
  final String? ipAddress;

  /// The dotted action code turned into something a person can read.
  String get label => switch (action) {
        'auth.login.succeeded' => 'Signed in',
        'auth.login.failed' => 'Failed sign-in attempt',
        'auth.account.locked' => 'Account locked after failed attempts',
        'auth.registered' => 'Account created',
        'auth.token.refreshed' => 'Session renewed',
        'auth.token.reuse_detected' => 'Session ended for security',
        'auth.logout' => 'Signed out',
        'auth.password.changed' => 'Password changed',
        'card.issued' => 'Card issued',
        'card.frozen' => 'Card frozen',
        'card.unfrozen' => 'Card unfrozen',
        'card.terminated' => 'Card closed',
        'card.details.viewed' => 'Card details revealed',
        'card.limits.changed' => 'Spending limits changed',
        'deposit.detected' => 'Deposit detected',
        'deposit.credited' => 'Deposit credited',
        'quote.issued' => 'Price quoted',
        'payment.executed' => 'Payment made',
        'payment.declined' => 'Payment declined',
        'profile.updated' => 'Profile updated',
        _ => action,
      };

  /// Entries the user should look twice at.
  bool get isSecuritySensitive =>
      action == 'auth.login.failed' ||
      action == 'auth.account.locked' ||
      action == 'auth.token.reuse_detected' ||
      action == 'card.details.viewed' ||
      action == 'payment.declined';
}

/// A crypto receive address.
class DepositAddress {
  const DepositAddress({
    required this.asset,
    required this.network,
    required this.networkName,
    required this.address,
    required this.minConfirmations,
    required this.warning,
    this.addressTag,
  });

  factory DepositAddress.fromJson(Map<String, dynamic> json) {
    return DepositAddress(
      asset: json['asset'] as String,
      network: json['network'] as String,
      networkName: json['network_name'] as String? ?? json['network'] as String,
      address: json['address'] as String,
      minConfirmations: json['min_confirmations'] as int? ?? 0,
      warning: json['warning'] as String? ?? '',
      addressTag: json['address_tag'] as String?,
    );
  }

  final String asset;
  final String network;
  final String networkName;
  final String address;
  final int minConfirmations;

  /// The "wrong network destroys the funds" notice. Rendered prominently, not
  /// as fine print.
  final String warning;

  final String? addressTag;
}

/// A binding, time-limited price.
class Quote {
  const Quote({
    required this.id,
    required this.sourceAmount,
    required this.targetAmount,
    required this.rateDisplay,
    required this.feeTotal,
    required this.fees,
    required this.expiresAt,
    required this.secondsRemaining,
  });

  factory Quote.fromJson(Map<String, dynamic> json) {
    return Quote(
      id: json['id'] as String,
      sourceAmount:
          Money.fromJson(json['source_amount'] as Map<String, dynamic>),
      targetAmount:
          Money.fromJson(json['target_amount'] as Map<String, dynamic>),
      rateDisplay: json['rate_display'] as String? ?? '',
      feeTotal: Money.fromJson(json['fee_total'] as Map<String, dynamic>),
      fees: (json['fees'] as List<dynamic>? ?? [])
          .map((e) => FeeLine.fromJson(e as Map<String, dynamic>))
          .toList(),
      expiresAt: DateTime.parse(json['expires_at'] as String),
      secondsRemaining: json['seconds_remaining'] as int? ?? 0,
    );
  }

  final String id;
  final Money sourceAmount;
  final Money targetAmount;
  final String rateDisplay;
  final Money feeTotal;
  final List<FeeLine> fees;
  final DateTime expiresAt;
  final int secondsRemaining;

  /// Recomputed against the wall clock rather than trusting the value the
  /// server sent, because the request itself took time to arrive.
  int get liveSecondsRemaining {
    final left = expiresAt.difference(DateTime.now()).inSeconds;
    return left < 0 ? 0 : left;
  }

  bool get isExpired => liveSecondsRemaining == 0;
}

/// A deposit in progress.
class Deposit {
  const Deposit({
    required this.id,
    required this.asset,
    required this.networkName,
    required this.amount,
    required this.status,
    required this.confirmations,
    required this.requiredConfirmations,
    required this.progress,
    required this.createdAt,
  });

  factory Deposit.fromJson(Map<String, dynamic> json) {
    return Deposit(
      id: json['id'] as String,
      asset: json['asset'] as String,
      networkName: json['network_name'] as String? ?? '',
      amount: Money.fromJson(json['amount'] as Map<String, dynamic>),
      status: json['status'] as String,
      confirmations: json['confirmations'] as int? ?? 0,
      requiredConfirmations: json['required_confirmations'] as int? ?? 0,
      progress: (json['progress'] as num?)?.toDouble() ?? 0,
      createdAt: DateTime.parse(json['created_at'] as String),
    );
  }

  final String id;
  final String asset;
  final String networkName;
  final Money amount;
  final String status;
  final int confirmations;
  final int requiredConfirmations;
  final double progress;
  final DateTime createdAt;

  bool get isCredited => status == 'credited';
  bool get isPending => status == 'detected' || status == 'confirming';
}
