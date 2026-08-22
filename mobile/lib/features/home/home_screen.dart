import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../data/models.dart';
import '../../design/components/payment_card.dart';
import '../../design/components/surfaces.dart';
import '../../design/tokens.dart';
import '../../state/providers.dart';
import '../activity/transaction_row.dart';
import '../deposit/deposit_screen.dart';
import '../pay/pay_screen.dart';
import '../profile/profile_screen.dart';

/// The balance screen.
///
/// One number dominates, because it is the reason the app was opened.
/// Everything below it is progressively less loud: holdings, then actions,
/// then the card, then recent movement.
class HomeScreen extends ConsumerWidget {
  const HomeScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final user = ref.watch(currentUserProvider);
    final portfolio = ref.watch(portfolioProvider);
    final card = ref.watch(primaryCardProvider);
    final transactions = ref.watch(transactionsProvider);

    return SafeArea(
      bottom: false,
      child: RefreshIndicator(
        color: AppColors.accent,
        backgroundColor: AppColors.surfaceRaised,
        onRefresh: () => refreshHome(ref),
        child: CustomScrollView(
          // Always scrollable so pull-to-refresh works even when the content
          // is short enough to fit.
          physics: const AlwaysScrollableScrollPhysics(),
          slivers: [
            SliverPadding(
              padding: const EdgeInsets.fromLTRB(
                AppSpacing.page,
                AppSpacing.lg,
                AppSpacing.page,
                AppSpacing.giant + AppLayout.tabBarHeight,
              ),
              sliver: SliverList.list(
                children: [
                  _Greeting(name: user?.displayName ?? ''),
                  const SizedBox(height: AppSpacing.xxl),
                  _BalanceBlock(portfolio: portfolio),
                  const SizedBox(height: AppSpacing.xxl),
                  const _Actions(),
                  const SizedBox(height: AppSpacing.xxl),
                  if (card != null) ...[
                    PaymentCardMini(
                      lastFour: card.lastFour,
                      statusLabel: card.isFrozen ? 'Frozen' : 'Active',
                      frozen: card.isFrozen,
                      onTap: () {},
                    ),
                    const SizedBox(height: AppSpacing.xxl),
                  ],
                  SectionHeader(
                    title: 'Recent activity',
                    actionLabel: 'All',
                    onAction: () {},
                  ),
                  _RecentList(transactions: transactions),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _Greeting extends StatelessWidget {
  const _Greeting({required this.name});

  final String name;

  @override
  Widget build(BuildContext context) {
    return Row(
      children: [
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text('Welcome back', style: AppText.bodySmall),
              const SizedBox(height: AppSpacing.xxs),
              Text(
                name.isEmpty ? 'You' : name,
                style: AppText.titleLarge,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
              ),
            ],
          ),
        ),
        // The avatar is the way into profile and settings. Those are not a
        // daily destination, so they do not earn a slot in the tab bar.
        GestureDetector(
          onTap: () => Navigator.of(context).push(
            MaterialPageRoute<void>(builder: (_) => const ProfileScreen()),
          ),
          behavior: HitTestBehavior.opaque,
          child: Container(
            width: AppLayout.minTouchTarget,
            height: AppLayout.minTouchTarget,
            decoration: const BoxDecoration(
              color: AppColors.surfaceRaised,
              shape: BoxShape.circle,
            ),
            alignment: Alignment.center,
            child: Text(
              _initials(name),
              style: AppText.label.copyWith(color: AppColors.accent),
            ),
          ),
        ),
      ],
    );
  }

  static String _initials(String name) {
    final parts = name.trim().split(RegExp(r'\s+')).where((p) => p.isNotEmpty);
    if (parts.isEmpty) return '·';
    if (parts.length == 1) return parts.first.characters.first.toUpperCase();
    return (parts.first.characters.first + parts.last.characters.first)
        .toUpperCase();
  }
}

/// The headline balance plus a chip per holding.
class _BalanceBlock extends StatelessWidget {
  const _BalanceBlock({required this.portfolio});

  final AsyncValue<Portfolio> portfolio;

  @override
  Widget build(BuildContext context) {
    return portfolio.when(
      loading: () => Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text('TOTAL BALANCE', style: AppText.overline),
          const SizedBox(height: AppSpacing.md),
          // The skeleton reserves the real height, so the page does not jump
          // when the number arrives.
          const SkeletonBox(width: 240, height: 46),
          const SizedBox(height: AppSpacing.lg),
          const SkeletonBox(width: 180, height: 34, borderRadius: AppRadius.chip),
        ],
      ),
      error: (error, _) => _BalanceError(error: error),
      data: (data) {
        final funded = data.funded;

        return Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('TOTAL BALANCE', style: AppText.overline),
            const SizedBox(height: AppSpacing.sm),
            Row(
              crossAxisAlignment: CrossAxisAlignment.baseline,
              textBaseline: TextBaseline.alphabetic,
              children: [
                Flexible(
                  child: FittedBox(
                    fit: BoxFit.scaleDown,
                    alignment: Alignment.centerLeft,
                    child: Text(data.totalValue.display, style: AppText.balance),
                  ),
                ),
                const SizedBox(width: AppSpacing.sm),
                Text(
                  data.displayCurrency,
                  style: AppText.titleMedium.copyWith(
                    color: AppColors.textTertiary,
                  ),
                ),
              ],
            ),
            if (data.partial) ...[
              const SizedBox(height: AppSpacing.sm),
              Row(
                children: [
                  const Icon(
                    Icons.info_outline_rounded,
                    size: 14,
                    color: AppColors.warning,
                  ),
                  const SizedBox(width: AppSpacing.xs),
                  // Saying so is not optional: a total that silently omits a
                  // holding is a wrong number, not a rounded one.
                  Expanded(
                    child: Text(
                      'Some rates are unavailable, so this total is incomplete.',
                      style: AppText.bodySmall.copyWith(
                        color: AppColors.warning,
                      ),
                    ),
                  ),
                ],
              ),
            ],
            if (funded.isNotEmpty) ...[
              const SizedBox(height: AppSpacing.lg),
              Wrap(
                spacing: AppSpacing.sm,
                runSpacing: AppSpacing.sm,
                children: [
                  for (final balance in funded) _AssetChip(balance: balance),
                ],
              ),
            ],
          ],
        );
      },
    );
  }
}

class _BalanceError extends StatelessWidget {
  const _BalanceError({required this.error});

  final Object error;

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text('TOTAL BALANCE', style: AppText.overline),
        const SizedBox(height: AppSpacing.md),
        Text('—', style: AppText.balance.copyWith(color: AppColors.textTertiary)),
        const SizedBox(height: AppSpacing.sm),
        Text(
          // Never invent a balance. If it could not be loaded, the screen has
          // to say so rather than show a stale or zero figure.
          'Balance unavailable. Pull down to retry.',
          style: AppText.bodySmall.copyWith(color: AppColors.danger),
        ),
      ],
    );
  }
}

class _AssetChip extends StatelessWidget {
  const _AssetChip({required this.balance});

  final Balance balance;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.symmetric(
        horizontal: AppSpacing.md,
        vertical: AppSpacing.sm,
      ),
      decoration: BoxDecoration(
        color: AppColors.surfaceRaised,
        borderRadius: AppRadius.chip,
        border: Border.all(color: AppColors.border),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Container(
            width: 20,
            height: 20,
            decoration: const BoxDecoration(
              color: AppColors.iconWellAccent,
              shape: BoxShape.circle,
            ),
            alignment: Alignment.center,
            child: Text(
              balance.asset.characters.first,
              style: AppText.bodySmall.copyWith(
                color: AppColors.accent,
                fontWeight: FontWeight.w600,
                fontSize: 10,
              ),
            ),
          ),
          const SizedBox(width: AppSpacing.sm),
          Text(
            balance.total.display,
            style: AppText.amountSmall.copyWith(color: AppColors.textPrimary),
          ),
          const SizedBox(width: AppSpacing.xs),
          Text(
            balance.asset,
            style: AppText.bodySmall.copyWith(fontSize: 11),
          ),
        ],
      ),
    );
  }
}

class _Actions extends StatelessWidget {
  const _Actions();

  @override
  Widget build(BuildContext context) {
    return Row(
      mainAxisAlignment: MainAxisAlignment.spaceEvenly,
      children: [
        CircleAction(
          icon: Icons.south_west_rounded,
          label: 'Deposit',
          accent: true,
          onTap: () => Navigator.of(context).push(
            MaterialPageRoute<void>(builder: (_) => const DepositScreen()),
          ),
        ),
        CircleAction(
          icon: Icons.north_east_rounded,
          label: 'Send',
          onTap: () => ScaffoldMessenger.of(context)
            ..hideCurrentSnackBar()
            ..showSnackBar(
              const SnackBar(
                content: Text('On-chain withdrawals are not enabled yet.'),
              ),
            ),
        ),
        CircleAction(
          icon: Icons.credit_card_rounded,
          label: 'Pay',
          onTap: () => Navigator.of(context).push(
            MaterialPageRoute<void>(builder: (_) => const PayScreen()),
          ),
        ),
      ],
    );
  }
}

class _RecentList extends StatelessWidget {
  const _RecentList({required this.transactions});

  final AsyncValue<TransactionPage> transactions;

  @override
  Widget build(BuildContext context) {
    return transactions.when(
      loading: () => Column(
        children: List.generate(
          3,
          (i) => const Padding(
            padding: EdgeInsets.only(bottom: AppSpacing.sm),
            child: SkeletonBox(width: double.infinity, height: 64),
          ),
        ),
      ),
      error: (error, _) => AppPanel(
        child: Row(
          children: [
            const Icon(
              Icons.cloud_off_rounded,
              size: 18,
              color: AppColors.textTertiary,
            ),
            const SizedBox(width: AppSpacing.md),
            Expanded(
              child: Text(
                'Could not load activity.',
                style: AppText.bodyMedium,
              ),
            ),
          ],
        ),
      ),
      data: (page) {
        if (page.items.isEmpty) {
          return const _EmptyActivity();
        }

        final recent = page.items.take(5).toList();

        return AppRowGroup(
          dividerIndent: AppSpacing.lg + 40 + AppSpacing.md,
          children: [
            for (final transaction in recent)
              TransactionRow(transaction: transaction),
          ],
        );
      },
    );
  }
}

class _EmptyActivity extends StatelessWidget {
  const _EmptyActivity();

  @override
  Widget build(BuildContext context) {
    return AppPanel(
      padding: const EdgeInsets.symmetric(
        horizontal: AppSpacing.lg,
        vertical: AppSpacing.xxl,
      ),
      child: Column(
        children: [
          const IconWell(icon: Icons.receipt_long_rounded, size: 48),
          const SizedBox(height: AppSpacing.lg),
          Text('No activity yet', style: AppText.bodyLarge),
          const SizedBox(height: AppSpacing.xs),
          Text(
            'Deposit USDC or USDT to get started.',
            style: AppText.bodySmall,
            textAlign: TextAlign.center,
          ),
        ],
      ),
    );
  }
}
