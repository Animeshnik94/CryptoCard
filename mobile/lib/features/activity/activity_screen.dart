import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../data/models.dart';
import '../../design/components/surfaces.dart';
import '../../design/tokens.dart';
import '../../state/providers.dart';
import 'transaction_row.dart';

/// The history screen: filter chips, then movements grouped by day.
class ActivityScreen extends ConsumerWidget {
  const ActivityScreen({super.key});

  static const _filters = [
    (id: 'all', label: 'All'),
    (id: 'deposits', label: 'Deposits'),
    (id: 'payments', label: 'Payments'),
    (id: 'conversions', label: 'Conversions'),
  ];

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final filter = ref.watch(transactionFilterProvider);
    final transactions = ref.watch(transactionsProvider);

    return SafeArea(
      bottom: false,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(
              AppSpacing.page,
              AppSpacing.lg,
              AppSpacing.page,
              AppSpacing.lg,
            ),
            child: Text('Activity', style: AppText.titleLarge),
          ),

          // The chip row scrolls horizontally rather than wrapping, so the
          // header keeps one line and the list below never shifts.
          //
          // Sized by its content rather than pinned to a fixed height: a chip
          // grows with the system text scale, and a fixed box would clip it.
          SingleChildScrollView(
            scrollDirection: Axis.horizontal,
            padding: const EdgeInsets.symmetric(horizontal: AppSpacing.page),
            child: Row(
              children: [
                for (final item in _filters) ...[
                  AppChip(
                    label: item.label,
                    selected: filter == item.id,
                    onTap: () => ref
                        .read(transactionFilterProvider.notifier)
                        .state = item.id,
                  ),
                  if (item != _filters.last)
                    const SizedBox(width: AppSpacing.sm),
                ],
              ],
            ),
          ),

          const SizedBox(height: AppSpacing.lg),

          Expanded(
            child: RefreshIndicator(
              color: AppColors.accent,
              backgroundColor: AppColors.surfaceRaised,
              onRefresh: () => ref.refresh(transactionsProvider.future),
              child: transactions.when(
                loading: () => const _ActivityLoading(),
                error: (error, _) => const _ActivityError(),
                data: (page) => page.items.isEmpty
                    ? const _ActivityEmpty()
                    : _GroupedList(items: page.items),
              ),
            ),
          ),
        ],
      ),
    );
  }
}

/// Transactions grouped under Today / Yesterday / date headers.
///
/// A flat list of forty rows is unreadable; the headers give the eye somewhere
/// to rest and make "when did that happen" answerable by scanning.
class _GroupedList extends StatelessWidget {
  const _GroupedList({required this.items});

  final List<Transaction> items;

  @override
  Widget build(BuildContext context) {
    final groups = _group(items);

    return ListView.builder(
      physics: const AlwaysScrollableScrollPhysics(),
      padding: const EdgeInsets.fromLTRB(
        AppSpacing.page,
        0,
        AppSpacing.page,
        AppSpacing.giant + AppLayout.tabBarHeight,
      ),
      itemCount: groups.length,
      itemBuilder: (context, index) {
        final group = groups[index];

        return Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Padding(
              padding: EdgeInsets.only(
                left: AppSpacing.xs,
                top: index == 0 ? 0 : AppSpacing.xl,
                bottom: AppSpacing.md,
              ),
              child: Text(group.label, style: AppText.overline),
            ),
            AppRowGroup(
              dividerIndent: AppSpacing.lg + 40 + AppSpacing.md,
              children: [
                for (final transaction in group.items)
                  TransactionRow(transaction: transaction),
              ],
            ),
          ],
        );
      },
    );
  }

  static List<({String label, List<Transaction> items})> _group(
    List<Transaction> items,
  ) {
    final now = DateTime.now();
    final today = DateTime(now.year, now.month, now.day);
    final yesterday = today.subtract(const Duration(days: 1));
    final weekAgo = today.subtract(const Duration(days: 7));

    final buckets = <String, List<Transaction>>{};
    final order = <String>[];

    for (final item in items) {
      final day = DateTime(
        item.createdAt.year,
        item.createdAt.month,
        item.createdAt.day,
      );

      final label = switch (day) {
        _ when day == today => 'TODAY',
        _ when day == yesterday => 'YESTERDAY',
        _ when day.isAfter(weekAgo) => 'THIS WEEK',
        _ => 'EARLIER',
      };

      if (!buckets.containsKey(label)) {
        buckets[label] = [];
        order.add(label);
      }
      buckets[label]!.add(item);
    }

    return [
      for (final label in order) (label: label, items: buckets[label]!),
    ];
  }
}

class _ActivityLoading extends StatelessWidget {
  const _ActivityLoading();

  @override
  Widget build(BuildContext context) {
    return ListView(
      padding: const EdgeInsets.symmetric(horizontal: AppSpacing.page),
      children: [
        for (var i = 0; i < 6; i++)
          const Padding(
            padding: EdgeInsets.only(bottom: AppSpacing.sm),
            child: SkeletonBox(width: double.infinity, height: 64),
          ),
      ],
    );
  }
}

class _ActivityEmpty extends StatelessWidget {
  const _ActivityEmpty();

  @override
  Widget build(BuildContext context) {
    // Still scrollable, so pull-to-refresh works on an empty list.
    return ListView(
      physics: const AlwaysScrollableScrollPhysics(),
      children: [
        const SizedBox(height: AppSpacing.giant),
        Center(
          child: Column(
            children: [
              const IconWell(icon: Icons.receipt_long_rounded, size: 56),
              const SizedBox(height: AppSpacing.lg),
              Text('Nothing here yet', style: AppText.bodyLarge),
              const SizedBox(height: AppSpacing.xs),
              Text('Your transactions will appear here.',
                  style: AppText.bodySmall),
            ],
          ),
        ),
      ],
    );
  }
}

class _ActivityError extends StatelessWidget {
  const _ActivityError();

  @override
  Widget build(BuildContext context) {
    return ListView(
      physics: const AlwaysScrollableScrollPhysics(),
      children: [
        const SizedBox(height: AppSpacing.giant),
        Center(
          child: Column(
            children: [
              const IconWell(icon: Icons.cloud_off_rounded, size: 56),
              const SizedBox(height: AppSpacing.lg),
              Text('Could not load activity', style: AppText.bodyLarge),
              const SizedBox(height: AppSpacing.xs),
              Text('Pull down to try again.', style: AppText.bodySmall),
            ],
          ),
        ),
      ],
    );
  }
}
