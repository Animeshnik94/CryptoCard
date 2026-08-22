import 'package:flutter/material.dart';

import '../../data/models.dart';
import '../../design/components/surfaces.dart';

/// One history row.
///
/// Shared by the home screen and the activity screen so a transaction looks
/// identical wherever it appears — the same movement rendered two ways is a
/// small thing that makes an app feel assembled from parts.
class TransactionRow extends StatelessWidget {
  const TransactionRow({required this.transaction, this.onTap, super.key});

  final Transaction transaction;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    return AppRow(
      leading: IconWell(
        icon: _icon,
        accent: transaction.isIncoming,
      ),
      title: transaction.title,
      subtitle: _subtitle,
      trailing: AmountText(
        text: transaction.signedAmount,
        positive: transaction.isIncoming,
      ),
      trailingSubtitle: _relativeTime(transaction.createdAt),
      onTap: onTap,
    );
  }

  IconData get _icon {
    if (transaction.isDeclined) return Icons.block_rounded;

    return switch (transaction.type) {
      'deposit' => Icons.south_west_rounded,
      'withdrawal' => Icons.north_east_rounded,
      'conversion' => Icons.swap_horiz_rounded,
      'card_payment' => Icons.credit_card_rounded,
      'card_refund' => Icons.undo_rounded,
      'fee' => Icons.percent_rounded,
      _ => Icons.circle_outlined,
    };
  }

  String get _subtitle {
    if (transaction.isDeclined) return 'Declined';
    if (transaction.isPending) return 'Pending';

    if (transaction.merchantCity != null &&
        transaction.merchantCity!.isNotEmpty) {
      return transaction.merchantCity!;
    }

    return switch (transaction.type) {
      'deposit' => 'Deposit',
      'card_payment' => 'Card payment',
      'conversion' =>
        '${transaction.sourceAmount.asset} → ${transaction.targetAmount.asset}',
      'withdrawal' => 'Withdrawal',
      'card_refund' => 'Refund',
      _ => transaction.status,
    };
  }

  /// Short relative time.
  ///
  /// A full timestamp in a list row is noise — the user is scanning, not
  /// auditing. The exact time lives on the detail screen.
  static String _relativeTime(DateTime when) {
    final diff = DateTime.now().difference(when);

    if (diff.inSeconds < 60) return 'now';
    if (diff.inMinutes < 60) return '${diff.inMinutes}m';
    if (diff.inHours < 24) return '${diff.inHours}h';
    if (diff.inDays < 7) return '${diff.inDays}d';
    if (diff.inDays < 365) return '${(diff.inDays / 7).floor()}w';
    return '${(diff.inDays / 365).floor()}y';
  }
}
