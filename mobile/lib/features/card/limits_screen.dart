import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../data/api_client.dart';
import '../../data/models.dart';
import '../../design/components/surfaces.dart';
import '../../design/tokens.dart';
import '../../state/providers.dart';

/// Spending caps.
///
/// A user may tighten their limits freely but cannot raise them past what
/// their verification tier allows. The server enforces that ceiling; this
/// screen surfaces the refusal in a form the user can act on rather than as a
/// bare rejection.
class LimitsScreen extends ConsumerStatefulWidget {
  const LimitsScreen({required this.card, super.key});

  final PaymentCard card;

  @override
  ConsumerState<LimitsScreen> createState() => _LimitsScreenState();
}

class _LimitsScreenState extends ConsumerState<LimitsScreen> {
  late final _daily = TextEditingController(
    text: widget.card.limits.daily?.display ?? '',
  );
  late final _monthly = TextEditingController(
    text: widget.card.limits.monthly?.display ?? '',
  );
  late final _perTransaction = TextEditingController(
    text: widget.card.limits.perTransaction?.display ?? '',
  );

  bool _busy = false;
  String? _error;

  @override
  void dispose() {
    _daily.dispose();
    _monthly.dispose();
    _perTransaction.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    setState(() {
      _busy = true;
      _error = null;
    });

    try {
      await ref.read(repositoryProvider).updateLimits(
            widget.card.id,
            daily: _value(_daily),
            monthly: _value(_monthly),
            perTransaction: _value(_perTransaction),
          );

      ref.invalidate(cardsProvider);

      if (mounted) {
        Navigator.of(context).pop();
        ScaffoldMessenger.of(context)
          ..hideCurrentSnackBar()
          ..showSnackBar(const SnackBar(content: Text('Limits updated')));
      }
    } on ApiException catch (error) {
      if (mounted) setState(() => _error = error.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  /// An untouched field is left alone rather than sent as an empty value,
  /// which the server would read as a change to zero.
  String? _value(TextEditingController controller) {
    final text = controller.text.trim();
    return text.isEmpty ? null : text;
  }

  @override
  Widget build(BuildContext context) {
    final currency = widget.card.settlementCurrency;

    return AmbientBackground(
      child: Scaffold(
        backgroundColor: Colors.transparent,
        appBar: AppBar(title: const Text('Spending limits')),
        body: ListView(
          padding: const EdgeInsets.fromLTRB(
            AppSpacing.page,
            AppSpacing.sm,
            AppSpacing.page,
            AppSpacing.giant,
          ),
          children: [
            Text(
              'Lower these any time. Raising them past your verification tier '
              'needs additional checks.',
              style: AppText.bodyMedium,
            ),
            const SizedBox(height: AppSpacing.xxl),

            _LimitField(
              controller: _perTransaction,
              label: 'Per transaction',
              currency: currency,
              helper: 'The most a single payment can be',
            ),
            const SizedBox(height: AppSpacing.xl),
            _LimitField(
              controller: _daily,
              label: 'Daily',
              currency: currency,
              helper: 'Resets at midnight UTC',
            ),
            const SizedBox(height: AppSpacing.xl),
            _LimitField(
              controller: _monthly,
              label: 'Monthly',
              currency: currency,
              helper: 'Resets on the first of the month',
            ),

            if (_error != null) ...[
              const SizedBox(height: AppSpacing.xl),
              Container(
                padding: const EdgeInsets.all(AppSpacing.md),
                decoration: BoxDecoration(
                  color: AppColors.danger.withValues(alpha: 0.10),
                  borderRadius: AppRadius.row,
                  border: Border.all(
                    color: AppColors.danger.withValues(alpha: 0.35),
                  ),
                ),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    const Icon(
                      Icons.error_outline_rounded,
                      size: 18,
                      color: AppColors.danger,
                    ),
                    const SizedBox(width: AppSpacing.md),
                    Expanded(
                      child: Text(
                        _error!,
                        style: AppText.bodySmall
                            .copyWith(color: AppColors.danger),
                      ),
                    ),
                  ],
                ),
              ),
            ],

            const SizedBox(height: AppSpacing.xxl),

            FilledButton(
              onPressed: _busy ? null : _save,
              child: _busy
                  ? const SizedBox(
                      width: 20,
                      height: 20,
                      child: CircularProgressIndicator(
                        strokeWidth: 2,
                        color: AppColors.onAccent,
                      ),
                    )
                  : const Text('Save limits'),
            ),
          ],
        ),
      ),
    );
  }
}

class _LimitField extends StatelessWidget {
  const _LimitField({
    required this.controller,
    required this.label,
    required this.currency,
    required this.helper,
  });

  final TextEditingController controller;
  final String label;
  final String currency;
  final String helper;

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(label.toUpperCase(), style: AppText.overline),
        const SizedBox(height: AppSpacing.sm),
        TextField(
          controller: controller,
          keyboardType: const TextInputType.numberWithOptions(decimal: true),
          style: AppText.bodyLarge,
          inputFormatters: [
            // Digits and at most one decimal point, at most two places —
            // matching what a fiat amount can actually be.
            FilteringTextInputFormatter.allow(RegExp(r'^\d*\.?\d{0,2}')),
          ],
          decoration: InputDecoration(
            hintText: 'No limit',
            suffixText: currency,
            suffixStyle: AppText.label,
          ),
        ),
        const SizedBox(height: AppSpacing.sm),
        Text(helper, style: AppText.bodySmall),
      ],
    );
  }
}
