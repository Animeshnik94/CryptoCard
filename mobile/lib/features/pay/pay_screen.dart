import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../data/api_client.dart';
import '../../data/models.dart';
import '../../design/components/surfaces.dart';
import '../../design/tokens.dart';
import '../../state/providers.dart';

/// Enter an amount, get a price, pay it.
///
/// The flow is deliberately two steps. The user types what the merchant must
/// receive, then sees exactly what it will cost them — including every fee —
/// and only then commits. Nothing is charged from this screen without that
/// second confirmation.
class PayScreen extends ConsumerStatefulWidget {
  const PayScreen({super.key});

  @override
  ConsumerState<PayScreen> createState() => _PayScreenState();
}

class _PayScreenState extends ConsumerState<PayScreen> {
  final _merchant = TextEditingController();
  String _amount = '';

  /// The card's settlement currency. Fixed for now — a card settles in one
  /// currency, so offering a picker here would only invite a mismatch the
  /// server would refuse.
  final String _currency = 'EUR';
  bool _busy = false;
  String? _error;

  @override
  void dispose() {
    _merchant.dispose();
    super.dispose();
  }

  bool get _valid {
    final parsed = double.tryParse(_amount);
    return parsed != null && parsed > 0;
  }

  void _digit(String value) {
    setState(() {
      _error = null;

      if (value == '⌫') {
        if (_amount.isNotEmpty) {
          _amount = _amount.substring(0, _amount.length - 1);
        }
        return;
      }

      if (value == '.') {
        if (_amount.contains('.')) return;
        _amount = _amount.isEmpty ? '0.' : '$_amount.';
        return;
      }

      // Cap at the currency's precision — a third decimal place in EUR is not
      // a number the user can actually be charged.
      final dot = _amount.indexOf('.');
      if (dot >= 0 && _amount.length - dot > 2) return;
      if (_amount.replaceAll('.', '').length >= 9) return;

      _amount = _amount == '0' ? value : '$_amount$value';
    });
  }

  Future<void> _requestQuote() async {
    if (!_valid || _busy) return;

    setState(() {
      _busy = true;
      _error = null;
    });

    try {
      final quote = await ref.read(repositoryProvider).quote(
            targetAmount: _amount,
            targetAsset: _currency,
          );

      if (!mounted) return;

      final paid = await showModalBottomSheet<bool>(
        context: context,
        isScrollControlled: true,
        backgroundColor: Colors.transparent,
        builder: (_) => PaymentPreviewSheet(
          quote: quote,
          merchantName: _merchant.text.trim(),
        ),
      );

      if (paid == true && mounted) {
        Navigator.of(context).pop();
      }
    } on ApiException catch (error) {
      if (mounted) setState(() => _error = error.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    return AmbientBackground(
      child: Scaffold(
        backgroundColor: Colors.transparent,
        appBar: AppBar(title: const Text('Pay')),
        body: SafeArea(
          child: Column(
            children: [
              Expanded(
                child: Column(
                  mainAxisAlignment: MainAxisAlignment.center,
                  children: [
                    Text('MERCHANT RECEIVES', style: AppText.overline),
                    const SizedBox(height: AppSpacing.lg),
                    Row(
                      mainAxisAlignment: MainAxisAlignment.center,
                      crossAxisAlignment: CrossAxisAlignment.baseline,
                      textBaseline: TextBaseline.alphabetic,
                      children: [
                        Text(
                          _amount.isEmpty ? '0' : _amount,
                          style: AppText.balance.copyWith(
                            fontSize: 52,
                            color: _amount.isEmpty
                                ? AppColors.textDisabled
                                : AppColors.textPrimary,
                          ),
                        ),
                        const SizedBox(width: AppSpacing.sm),
                        Text(
                          _currency,
                          style: AppText.titleMedium.copyWith(
                            color: AppColors.textTertiary,
                          ),
                        ),
                      ],
                    ),
                    if (_error != null) ...[
                      const SizedBox(height: AppSpacing.lg),
                      Padding(
                        padding: const EdgeInsets.symmetric(
                          horizontal: AppSpacing.page,
                        ),
                        child: Text(
                          _error!,
                          style: AppText.bodySmall
                              .copyWith(color: AppColors.danger),
                          textAlign: TextAlign.center,
                        ),
                      ),
                    ],
                  ],
                ),
              ),

              Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: AppSpacing.page,
                ),
                child: TextField(
                  controller: _merchant,
                  textAlign: TextAlign.center,
                  style: AppText.bodyLarge,
                  decoration: const InputDecoration(
                    hintText: 'Merchant (optional)',
                    filled: false,
                    border: InputBorder.none,
                    enabledBorder: InputBorder.none,
                    focusedBorder: InputBorder.none,
                  ),
                ),
              ),

              const SizedBox(height: AppSpacing.lg),
              _Keypad(onKey: _digit),
              const SizedBox(height: AppSpacing.lg),

              Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: AppSpacing.page,
                ),
                child: FilledButton(
                  onPressed: _valid && !_busy ? _requestQuote : null,
                  child: _busy
                      ? const SizedBox(
                          width: 20,
                          height: 20,
                          child: CircularProgressIndicator(
                            strokeWidth: 2,
                            color: AppColors.onAccent,
                          ),
                        )
                      : const Text('Continue'),
                ),
              ),
              const SizedBox(height: AppSpacing.xl),
            ],
          ),
        ),
      ),
    );
  }
}

/// A numeric keypad.
///
/// A full keyboard for an amount gives the user letters they cannot use and
/// takes half the screen. Large fixed targets are also far harder to mis-tap,
/// which matters more here than on any other screen.
class _Keypad extends StatelessWidget {
  const _Keypad({required this.onKey});

  final ValueChanged<String> onKey;

  static const _keys = [
    ['1', '2', '3'],
    ['4', '5', '6'],
    ['7', '8', '9'],
    ['.', '0', '⌫'],
  ];

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.symmetric(horizontal: AppSpacing.page),
      child: Column(
        children: [
          for (final row in _keys)
            Row(
              children: [
                for (final key in row)
                  Expanded(
                    child: _Key(label: key, onTap: () => onKey(key)),
                  ),
              ],
            ),
        ],
      ),
    );
  }
}

class _Key extends StatelessWidget {
  const _Key({required this.label, required this.onTap});

  final String label;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return Material(
      color: Colors.transparent,
      child: InkWell(
        onTap: () {
          HapticFeedback.selectionClick();
          onTap();
        },
        borderRadius: AppRadius.panel,
        child: SizedBox(
          height: 60,
          child: Center(
            child: Text(
              label,
              style: AppText.displayLarge.copyWith(fontSize: 26),
            ),
          ),
        ),
      ),
    );
  }
}

/// The Pre-Payment Preview.
///
/// Every number the user is about to be charged, itemised, with the countdown
/// that governs it. The confirm button dies with the quote — that is the whole
/// point: what was approved and what is charged are the same figure, or the
/// user gets asked again.
class PaymentPreviewSheet extends ConsumerStatefulWidget {
  const PaymentPreviewSheet({
    required this.quote,
    this.merchantName,
    super.key,
  });

  final Quote quote;
  final String? merchantName;

  @override
  ConsumerState<PaymentPreviewSheet> createState() =>
      _PaymentPreviewSheetState();
}

class _PaymentPreviewSheetState extends ConsumerState<PaymentPreviewSheet> {
  Timer? _ticker;
  int _remaining = 0;
  bool _paying = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    _remaining = widget.quote.liveSecondsRemaining;
    _ticker = Timer.periodic(const Duration(seconds: 1), (_) {
      if (!mounted) return;
      setState(() => _remaining = widget.quote.liveSecondsRemaining);
      if (_remaining == 0) _ticker?.cancel();
    });
  }

  @override
  void dispose() {
    _ticker?.cancel();
    super.dispose();
  }

  Future<void> _pay() async {
    if (_remaining == 0 || _paying) return;

    setState(() {
      _paying = true;
      _error = null;
    });

    try {
      final card = ref.read(primaryCardProvider);

      await ref.read(repositoryProvider).pay(
            quoteId: widget.quote.id,
            // A fresh key per attempt. Reusing one across attempts would make
            // a retry after a genuine failure replay the old response.
            idempotencyKey: UniqueKey().toString() +
                DateTime.now().microsecondsSinceEpoch.toString(),
            cardId: card?.id,
            merchantName: widget.merchantName?.isEmpty ?? true
                ? null
                : widget.merchantName,
          );

      ref.invalidate(portfolioProvider);
      ref.invalidate(transactionsProvider);

      if (mounted) Navigator.of(context).pop(true);
    } on ApiException catch (error) {
      if (mounted) {
        setState(() {
          _error = error.message;
          _paying = false;
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final quote = widget.quote;
    final expired = _remaining == 0;

    return Container(
      decoration: const BoxDecoration(
        color: AppColors.surfaceRaised,
        borderRadius: BorderRadius.vertical(
          top: Radius.circular(AppRadius.xxl),
        ),
      ),
      padding: EdgeInsets.only(
        left: AppSpacing.page,
        right: AppSpacing.page,
        top: AppSpacing.lg,
        bottom: AppSpacing.xl + MediaQuery.viewInsetsOf(context).bottom,
      ),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Center(
            child: Container(
              width: 36,
              height: 4,
              decoration: BoxDecoration(
                color: AppColors.borderStrong,
                borderRadius: BorderRadius.circular(2),
              ),
            ),
          ),
          const SizedBox(height: AppSpacing.xl),

          Text('Confirm payment', style: AppText.titleLarge),
          const SizedBox(height: AppSpacing.xxl),

          Center(
            child: Column(
              children: [
                Text('YOU PAY', style: AppText.overline),
                const SizedBox(height: AppSpacing.sm),
                Text(
                  quote.sourceAmount.formatted,
                  style: AppText.displayLarge,
                ),
                const SizedBox(height: AppSpacing.md),
                const Icon(
                  Icons.arrow_downward_rounded,
                  size: 18,
                  color: AppColors.textTertiary,
                ),
                const SizedBox(height: AppSpacing.md),
                Text('MERCHANT RECEIVES', style: AppText.overline),
                const SizedBox(height: AppSpacing.sm),
                Text(
                  quote.targetAmount.formatted,
                  style: AppText.titleLarge.copyWith(color: AppColors.accent),
                ),
              ],
            ),
          ),

          const SizedBox(height: AppSpacing.xxl),

          AppPanel(
            color: AppColors.surface,
            child: Column(
              children: [
                _PreviewRow(label: 'Rate', value: quote.rateDisplay),
                // Each fee is its own line. A single "fees" total invites the
                // question of what is in it, and the honest answer is cheap
                // to give.
                for (final fee in quote.fees) ...[
                  const SizedBox(height: AppSpacing.md),
                  _PreviewRow(
                    label: fee.ratePercent != null
                        ? '${fee.description} (${fee.ratePercent}%)'
                        : fee.description,
                    value: fee.amount.formatted,
                  ),
                ],
                const SizedBox(height: AppSpacing.md),
                const Divider(),
                const SizedBox(height: AppSpacing.md),
                _PreviewRow(
                  label: 'Total fees',
                  value: quote.feeTotal.formatted,
                  emphasised: true,
                ),
              ],
            ),
          ),

          const SizedBox(height: AppSpacing.lg),
          _Countdown(remaining: _remaining),

          if (_error != null) ...[
            const SizedBox(height: AppSpacing.lg),
            Text(
              _error!,
              style: AppText.bodySmall.copyWith(color: AppColors.danger),
              textAlign: TextAlign.center,
            ),
          ],

          const SizedBox(height: AppSpacing.xl),

          FilledButton(
            onPressed: expired || _paying ? null : _pay,
            child: _paying
                ? const SizedBox(
                    width: 20,
                    height: 20,
                    child: CircularProgressIndicator(
                      strokeWidth: 2,
                      color: AppColors.onAccent,
                    ),
                  )
                : Text(expired ? 'Price expired' : 'Confirm and pay'),
          ),

          if (expired) ...[
            const SizedBox(height: AppSpacing.sm),
            TextButton(
              onPressed: () => Navigator.of(context).pop(false),
              child: const Text('Get a new price'),
            ),
          ],
        ],
      ),
    );
  }
}

class _PreviewRow extends StatelessWidget {
  const _PreviewRow({
    required this.label,
    required this.value,
    this.emphasised = false,
  });

  final String label;
  final String value;
  final bool emphasised;

  @override
  Widget build(BuildContext context) {
    return Row(
      children: [
        Expanded(
          child: Text(
            label,
            style: emphasised
                ? AppText.bodyLarge
                : AppText.bodyMedium,
          ),
        ),
        Text(
          value,
          style: AppText.amountSmall.copyWith(
            color: AppColors.textPrimary,
            fontWeight: emphasised ? FontWeight.w600 : FontWeight.w500,
          ),
        ),
      ],
    );
  }
}

/// The quote countdown.
///
/// Turns amber in the last ten seconds. The user needs a moment's warning that
/// the number is about to stop being valid, not a button that silently dies.
class _Countdown extends StatelessWidget {
  const _Countdown({required this.remaining});

  final int remaining;

  @override
  Widget build(BuildContext context) {
    final expired = remaining == 0;
    final urgent = remaining > 0 && remaining <= 10;

    final color = expired
        ? AppColors.danger
        : urgent
            ? AppColors.warning
            : AppColors.textTertiary;

    return Row(
      mainAxisAlignment: MainAxisAlignment.center,
      children: [
        Icon(
          expired ? Icons.timer_off_outlined : Icons.timer_outlined,
          size: 15,
          color: color,
        ),
        const SizedBox(width: AppSpacing.sm),
        Text(
          expired
              ? 'This price has expired'
              : 'Price held for ${remaining}s',
          style: AppText.bodySmall.copyWith(color: color),
        ),
      ],
    );
  }
}
