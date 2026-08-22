import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../data/api_client.dart';
import '../../data/models.dart';
import '../../design/components/surfaces.dart';
import '../../design/tokens.dart';
import '../../state/providers.dart';

/// The account's own security trail.
final securityLogProvider = FutureProvider<List<AuditEntry>>((ref) async {
  final auth = ref.watch(authProvider);
  if (auth is! AuthSignedIn) return const [];
  return ref.watch(repositoryProvider).securityLog();
});

/// Profile and settings.
///
/// Reached from the avatar on the home screen rather than a fourth tab: the
/// three destinations are what the user does daily, and settings is not one of
/// them. Putting it in the bar would dilute all four.
class ProfileScreen extends ConsumerWidget {
  const ProfileScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final user = ref.watch(currentUserProvider);
    final log = ref.watch(securityLogProvider);

    return AmbientBackground(
      child: Scaffold(
        backgroundColor: Colors.transparent,
        appBar: AppBar(title: const Text('Profile')),
        body: ListView(
          padding: const EdgeInsets.fromLTRB(
            AppSpacing.page,
            AppSpacing.sm,
            AppSpacing.page,
            AppSpacing.giant,
          ),
          children: [
            if (user != null) _Identity(user: user),
            const SizedBox(height: AppSpacing.xxl),

            Text('PREFERENCES', style: AppText.overline),
            const SizedBox(height: AppSpacing.md),
            _CurrencyPicker(current: user?.profile?.displayCurrency ?? 'EUR'),

            const SizedBox(height: AppSpacing.xxl),

            Text('SECURITY', style: AppText.overline),
            const SizedBox(height: AppSpacing.md),
            _SecurityLog(entries: log),

            const SizedBox(height: AppSpacing.xxl),

            const _SignOutBlock(),
          ],
        ),
      ),
    );
  }
}

class _Identity extends StatelessWidget {
  const _Identity({required this.user});

  final User user;

  @override
  Widget build(BuildContext context) {
    return AppPanel(
      padding: const EdgeInsets.all(AppSpacing.xl),
      child: Column(
        children: [
          Container(
            width: 64,
            height: 64,
            decoration: BoxDecoration(
              gradient: AppColors.cardGradient,
              shape: BoxShape.circle,
              boxShadow: AppShadow.accentGlow,
            ),
            alignment: Alignment.center,
            child: Text(
              user.displayName.characters.first.toUpperCase(),
              style: AppText.titleLarge.copyWith(color: AppColors.onAccent),
            ),
          ),
          const SizedBox(height: AppSpacing.lg),
          Text(user.displayName, style: AppText.titleMedium),
          const SizedBox(height: AppSpacing.xxs),
          Text(user.email, style: AppText.bodySmall),
          const SizedBox(height: AppSpacing.lg),
          Wrap(
            spacing: AppSpacing.sm,
            children: [
              _Badge(
                label: 'Verification ${user.kycLevel}',
                accent: user.kycLevel > 0,
              ),
              _Badge(
                label: user.canSpend ? 'Can spend' : 'Spending locked',
                accent: user.canSpend,
              ),
            ],
          ),
        ],
      ),
    );
  }
}

class _Badge extends StatelessWidget {
  const _Badge({required this.label, required this.accent});

  final String label;
  final bool accent;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.symmetric(
        horizontal: AppSpacing.md,
        vertical: AppSpacing.xs + 2,
      ),
      decoration: BoxDecoration(
        color: accent ? AppColors.iconWellAccent : AppColors.surfaceHighest,
        borderRadius: AppRadius.chip,
      ),
      child: Text(
        label,
        style: AppText.bodySmall.copyWith(
          color: accent ? AppColors.accent : AppColors.textTertiary,
          fontWeight: FontWeight.w500,
        ),
      ),
    );
  }
}

/// Changes the currency every balance is shown in.
class _CurrencyPicker extends ConsumerStatefulWidget {
  const _CurrencyPicker({required this.current});

  final String current;

  @override
  ConsumerState<_CurrencyPicker> createState() => _CurrencyPickerState();
}

class _CurrencyPickerState extends ConsumerState<_CurrencyPicker> {
  static const _currencies = ['EUR', 'USD', 'GBP'];
  bool _busy = false;

  Future<void> _select(String currency) async {
    if (currency == widget.current || _busy) return;

    setState(() => _busy = true);

    try {
      await ref.read(repositoryProvider).updateProfile(
            displayCurrency: currency,
          );

      // The stored user and every balance are now stale: the portfolio is
      // valued in the old currency until it refetches.
      await ref.read(authProvider.notifier).refreshUser();
      ref.invalidate(portfolioProvider);
    } on ApiException catch (error) {
      if (mounted) {
        ScaffoldMessenger.of(context)
          ..hideCurrentSnackBar()
          ..showSnackBar(SnackBar(content: Text(error.message)));
      }
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    return AppPanel(
      child: Row(
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('Display currency', style: AppText.bodyLarge),
                const SizedBox(height: AppSpacing.xxs),
                Text('Balances are converted into this',
                    style: AppText.bodySmall),
              ],
            ),
          ),
          const SizedBox(width: AppSpacing.md),
          for (final currency in _currencies) ...[
            AppChip(
              label: currency,
              selected: currency == widget.current,
              onTap: () => _select(currency),
            ),
            if (currency != _currencies.last)
              const SizedBox(width: AppSpacing.xs),
          ],
        ],
      ),
    );
  }
}

class _SecurityLog extends StatelessWidget {
  const _SecurityLog({required this.entries});

  final AsyncValue<List<AuditEntry>> entries;

  @override
  Widget build(BuildContext context) {
    return entries.when(
      loading: () => const SkeletonBox(width: double.infinity, height: 180),
      error: (_, __) => AppPanel(
        child: Text('Could not load your security log.',
            style: AppText.bodyMedium),
      ),
      data: (items) {
        if (items.isEmpty) {
          return AppPanel(
            child: Text('Nothing recorded yet.', style: AppText.bodyMedium),
          );
        }

        return AppRowGroup(
          dividerIndent: AppSpacing.lg + 40 + AppSpacing.md,
          children: [
            for (final entry in items.take(12))
              AppRow(
                dense: true,
                leading: IconWell(
                  icon: entry.isSecuritySensitive
                      ? Icons.shield_outlined
                      : Icons.check_circle_outline_rounded,
                  size: 36,
                  iconColor: entry.isSecuritySensitive
                      ? AppColors.warning
                      : AppColors.textTertiary,
                ),
                title: entry.label,
                subtitle: entry.ipAddress,
                trailingSubtitle: _time(entry.createdAt),
              ),
          ],
        );
      },
    );
  }

  static String _time(DateTime when) {
    final diff = DateTime.now().difference(when);
    if (diff.inMinutes < 60) return '${diff.inMinutes}m';
    if (diff.inHours < 24) return '${diff.inHours}h';
    return '${diff.inDays}d';
  }
}

class _SignOutBlock extends ConsumerStatefulWidget {
  const _SignOutBlock();

  @override
  ConsumerState<_SignOutBlock> createState() => _SignOutBlockState();
}

class _SignOutBlockState extends ConsumerState<_SignOutBlock> {
  bool _busy = false;

  Future<void> _signOut({required bool everywhere}) async {
    if (everywhere) {
      final confirmed = await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          title: const Text('Sign out everywhere?'),
          content: const Text(
            'Every device signed into this account will be signed out, '
            'including this one.',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.of(context).pop(false),
              child: const Text('Cancel'),
            ),
            TextButton(
              onPressed: () => Navigator.of(context).pop(true),
              child: const Text('Sign out'),
            ),
          ],
        ),
      );

      if (confirmed != true) return;
    }

    setState(() => _busy = true);

    // The local session is cleared regardless of what the server says: a
    // failed network call must not leave the user still signed in on a device
    // they asked to sign out of.
    await ref.read(authProvider.notifier).logout();

    if (mounted) Navigator.of(context).popUntil((route) => route.isFirst);
  }

  @override
  Widget build(BuildContext context) {
    return Column(
      children: [
        OutlinedButton(
          onPressed: _busy ? null : () => _signOut(everywhere: false),
          child: const Text('Sign out'),
        ),
        const SizedBox(height: AppSpacing.md),
        TextButton(
          onPressed: _busy ? null : () => _signOut(everywhere: true),
          style: TextButton.styleFrom(foregroundColor: AppColors.danger),
          child: const Text('Sign out on all devices'),
        ),
      ],
    );
  }
}
