import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../data/api_client.dart';
import '../data/models.dart';
import '../data/repository.dart';

/// Where the API lives.
///
/// Overridable at build time so the same binary can point at a local server,
/// a staging host or production:
///
///   flutter run --dart-define=API_BASE_URL=http://192.168.1.20:8080
///
/// The default is localhost, which is correct for a desktop browser but not
/// for a phone on the same network — a phone resolving "localhost" reaches
/// itself, not the development machine.
const apiBaseUrl = String.fromEnvironment(
  'API_BASE_URL',
  defaultValue: 'http://localhost:8080',
);

final apiClientProvider = Provider<ApiClient>((ref) {
  final client = ApiClient(baseUrl: apiBaseUrl);

  client.onSessionExpired = () {
    // Refresh failed and the session is unrecoverable. Dropping the auth
    // state routes the app back to sign-in.
    ref.read(authProvider.notifier).forceSignOut();
  };

  ref.onDispose(() => debugPrint('api client disposed'));
  return client;
});

final repositoryProvider = Provider<CryptoCardRepository>((ref) {
  return CryptoCardRepository(ref.watch(apiClientProvider));
});

// ---------------------------------------------------------------------------
// Auth
// ---------------------------------------------------------------------------

/// Authentication state.
sealed class AuthState {
  const AuthState();
}

/// Before the stored session has been checked. The app shows a splash rather
/// than flashing the sign-in screen at a user who is already signed in.
class AuthUnknown extends AuthState {
  const AuthUnknown();
}

class AuthSignedOut extends AuthState {
  const AuthSignedOut({this.message});

  /// Explains an involuntary sign-out, e.g. after token reuse was detected.
  final String? message;
}

class AuthSignedIn extends AuthState {
  const AuthSignedIn(this.user);

  final User user;
}

class AuthNotifier extends Notifier<AuthState> {
  @override
  AuthState build() {
    // Resolve the stored session as soon as the notifier is first read.
    Future.microtask(restore);
    return const AuthUnknown();
  }

  CryptoCardRepository get _repo => ref.read(repositoryProvider);

  /// Loads a session from disk, if one is there and still valid.
  Future<void> restore() async {
    if (!await _repo.hasStoredSession()) {
      state = const AuthSignedOut();
      return;
    }

    try {
      state = AuthSignedIn(await _repo.me());
    } on ApiException {
      // The stored refresh token no longer works. Nothing to recover.
      state = const AuthSignedOut();
    }
  }

  Future<void> register({
    required String email,
    required String password,
    String? firstName,
    String? lastName,
  }) async {
    final session = await _repo.register(
      email: email,
      password: password,
      firstName: firstName,
      lastName: lastName,
    );
    state = AuthSignedIn(session.user);
    _invalidateUserData();
  }

  Future<void> login({required String email, required String password}) async {
    final session = await _repo.login(email: email, password: password);
    state = AuthSignedIn(session.user);
    _invalidateUserData();
  }

  Future<void> logout() async {
    await _repo.logout();
    state = const AuthSignedOut();
    _invalidateUserData();
  }

  /// Called by the client when a refresh fails mid-session.
  void forceSignOut() {
    state = const AuthSignedOut(
      message: 'Your session ended. Please sign in again.',
    );
    _invalidateUserData();
  }

  Future<void> refreshUser() async {
    if (state is! AuthSignedIn) return;
    try {
      state = AuthSignedIn(await _repo.me());
    } on ApiException {
      // A transient failure should not sign the user out; the interceptor
      // handles the cases that genuinely should.
    }
  }

  /// Drops every cache tied to the previous account.
  ///
  /// Without this, signing into a second account on the same device would
  /// briefly show the first account's balance — which for a finance app is
  /// not a cosmetic bug.
  void _invalidateUserData() {
    ref.invalidate(portfolioProvider);
    ref.invalidate(cardsProvider);
    ref.invalidate(transactionsProvider);
  }
}

final authProvider = NotifierProvider<AuthNotifier, AuthState>(
  AuthNotifier.new,
);

/// The signed-in user, or null.
final currentUserProvider = Provider<User?>((ref) {
  final auth = ref.watch(authProvider);
  return auth is AuthSignedIn ? auth.user : null;
});

// ---------------------------------------------------------------------------
// Data
// ---------------------------------------------------------------------------

final portfolioProvider = FutureProvider<Portfolio>((ref) async {
  // Depending on auth means these refetch on sign-in and clear on sign-out
  // without any manual wiring.
  final auth = ref.watch(authProvider);
  if (auth is! AuthSignedIn) {
    throw const ApiException(
      code: 'unauthorized',
      message: 'Sign in to see your balance.',
    );
  }

  return ref.watch(repositoryProvider).portfolio();
});

final cardsProvider = FutureProvider<List<PaymentCard>>((ref) async {
  final auth = ref.watch(authProvider);
  if (auth is! AuthSignedIn) return const [];

  return ref.watch(repositoryProvider).cards();
});

/// The card shown on the Card tab: the first live one.
final primaryCardProvider = Provider<PaymentCard?>((ref) {
  final cards = ref.watch(cardsProvider).valueOrNull ?? const [];
  if (cards.isEmpty) return null;

  return cards.firstWhere(
    (c) => !c.isTerminated,
    orElse: () => cards.first,
  );
});

/// The active history filter.
final transactionFilterProvider = StateProvider<String>((ref) => 'all');

final transactionsProvider = FutureProvider<TransactionPage>((ref) async {
  final auth = ref.watch(authProvider);
  if (auth is! AuthSignedIn) {
    return const TransactionPage(items: [], total: 0, hasMore: false);
  }

  final filter = ref.watch(transactionFilterProvider);

  final types = switch (filter) {
    'deposits' => ['deposit'],
    'payments' => ['card_payment'],
    'conversions' => ['conversion'],
    _ => <String>[],
  };

  return ref.watch(repositoryProvider).transactions(types: types);
});

/// Pulls everything the home screen shows.
///
/// Takes a [WidgetRef] because it is driven by pull-to-refresh, and reloads
/// the three sections in parallel rather than serially — three sequential
/// round trips would make the spinner sit there for no reason.
Future<void> refreshHome(WidgetRef ref) async {
  await Future.wait([
    ref.refresh(portfolioProvider.future),
    ref.refresh(cardsProvider.future),
    ref.refresh(transactionsProvider.future),
  ]);
}
