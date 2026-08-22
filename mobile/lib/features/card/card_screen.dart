import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../data/api_client.dart';
import '../../data/models.dart';
import '../../design/components/payment_card.dart';
import '../../design/components/surfaces.dart';
import '../../design/tokens.dart';
import '../../state/providers.dart';
import 'limits_screen.dart';

/// The card screen: the card itself, then what can be done with it.
class CardScreen extends ConsumerStatefulWidget {
  const CardScreen({super.key});

  @override
  ConsumerState<CardScreen> createState() => _CardScreenState();
}

class _CardScreenState extends ConsumerState<CardScreen> {
  /// The revealed number, held in memory only while it is on screen and
  /// dropped the moment the user leaves or the timer runs out.
  CardSecrets? _secrets;
  bool _busy = false;

  @override
  void dispose() {
    _secrets = null;
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final cards = ref.watch(cardsProvider);

    return SafeArea(
      bottom: false,
      child: cards.when(
        loading: () => const _CardLoading(),
        error: (error, _) => _CardError(error: error),
        data: (list) {
          final card = list.where((c) => !c.isTerminated).firstOrNull;
          if (card == null) return const _NoCard();
          return _CardBody(
            card: card,
            secrets: _secrets,
            busy: _busy,
            onReveal: () => _reveal(card),
            onHide: () => setState(() => _secrets = null),
            onToggleFreeze: () => _toggleFreeze(card),
          );
        },
      ),
    );
  }

  Future<void> _reveal(PaymentCard card) async {
    setState(() => _busy = true);

    try {
      final secrets = await ref.read(repositoryProvider).revealCard(card.id);
      if (!mounted) return;
      setState(() => _secrets = secrets);

      // Auto-hide. Leaving a PAN on screen indefinitely is how it ends up in
      // someone else's photo.
      final hideAfter = secrets.expiresAt.difference(DateTime.now());
      Future.delayed(hideAfter.isNegative ? Duration.zero : hideAfter, () {
        if (mounted) setState(() => _secrets = null);
      });
    } on ApiException catch (error) {
      _toast(error.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _toggleFreeze(PaymentCard card) async {
    setState(() => _busy = true);

    try {
      final repo = ref.read(repositoryProvider);
      card.isFrozen
          ? await repo.unfreezeCard(card.id)
          : await repo.freezeCard(card.id);

      // Hide the number if the card was just frozen — showing live details
      // for a blocked card is contradictory.
      if (!card.isFrozen) setState(() => _secrets = null);

      ref.invalidate(cardsProvider);
    } on ApiException catch (error) {
      _toast(error.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  void _toast(String message) {
    if (!mounted) return;
    ScaffoldMessenger.of(context)
      ..hideCurrentSnackBar()
      ..showSnackBar(SnackBar(content: Text(message)));
  }
}

class _CardBody extends StatelessWidget {
  const _CardBody({
    required this.card,
    required this.secrets,
    required this.busy,
    required this.onReveal,
    required this.onHide,
    required this.onToggleFreeze,
  });

  final PaymentCard card;
  final CardSecrets? secrets;
  final bool busy;
  final VoidCallback onReveal;
  final VoidCallback onHide;
  final VoidCallback onToggleFreeze;

  bool get _revealed => secrets != null;

  @override
  Widget build(BuildContext context) {
    return ListView(
      padding: const EdgeInsets.fromLTRB(
        AppSpacing.page,
        AppSpacing.lg,
        AppSpacing.page,
        AppSpacing.giant + AppLayout.tabBarHeight,
      ),
      children: [
        Text('Your card', style: AppText.titleLarge),
        const SizedBox(height: AppSpacing.xl),

        PaymentCardFace(
          lastFour: card.lastFour,
          cardholderName: card.cardholderName,
          expiry: _revealed ? secrets!.expiry : card.expiry,
          brand: card.brandLabel,
          frozen: card.isFrozen,
          revealedNumber: secrets?.pan,
          cvv: secrets?.cvv,
        ),

        if (_revealed) ...[
          const SizedBox(height: AppSpacing.md),
          _RevealNotice(secrets: secrets!, onHide: onHide),
        ],

        const SizedBox(height: AppSpacing.xl),

        // Apple Pay only makes sense on a real device with a Wallet.
        FilledButton.icon(
          onPressed: card.applePayAdded || card.isFrozen ? null : () {},
          style: FilledButton.styleFrom(
            backgroundColor: AppColors.textPrimary,
            foregroundColor: AppColors.background,
          ),
          icon: const Icon(Icons.apple_rounded, size: 20),
          label: Text(card.applePayAdded ? 'Added to Apple Pay' : 'Add to Apple Pay'),
        ),

        const SizedBox(height: AppSpacing.xl),

        AppRowGroup(
          dividerIndent: AppSpacing.lg + 40 + AppSpacing.md,
          children: [
            AppRow(
              leading: IconWell(
                icon: card.isFrozen
                    ? Icons.play_arrow_rounded
                    : Icons.ac_unit_rounded,
                accent: card.isFrozen,
              ),
              title: card.isFrozen ? 'Unfreeze card' : 'Freeze card',
              subtitle: card.isFrozen
                  ? 'Payments are blocked right now'
                  : 'Block payments instantly',
              onTap: busy ? null : onToggleFreeze,
              showChevron: true,
            ),
            AppRow(
              leading: const IconWell(icon: Icons.visibility_outlined),
              title: _revealed ? 'Hide card details' : 'Show card details',
              subtitle: _revealed ? 'Hides automatically' : 'Number, expiry, CVV',
              onTap: busy ? null : (_revealed ? onHide : onReveal),
              showChevron: true,
            ),
            AppRow(
              leading: const IconWell(icon: Icons.tune_rounded),
              title: 'Spending limits',
              subtitle: 'Daily and monthly caps',
              showChevron: true,
              onTap: () => Navigator.of(context).push(
                MaterialPageRoute<void>(
                  builder: (_) => LimitsScreen(card: card),
                ),
              ),
            ),
          ],
        ),

        const SizedBox(height: AppSpacing.xl),

        AppPanel(
          child: Column(
            children: [
              _MetaRow(
                label: 'Daily limit',
                value: card.limits.daily?.formatted ?? 'No limit',
              ),
              const SizedBox(height: AppSpacing.md),
              _MetaRow(
                label: 'Monthly limit',
                value: card.limits.monthly?.formatted ?? 'No limit',
              ),
              const SizedBox(height: AppSpacing.md),
              _MetaRow(
                label: 'Issued',
                value: _formatDate(card.createdAt),
              ),
            ],
          ),
        ),
      ],
    );
  }

  static String _formatDate(DateTime date) {
    const months = [
      'Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun',
      'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec',
    ];
    return '${date.day} ${months[date.month - 1]} ${date.year}';
  }
}

class _MetaRow extends StatelessWidget {
  const _MetaRow({required this.label, required this.value});

  final String label;
  final String value;

  @override
  Widget build(BuildContext context) {
    return Row(
      children: [
        Expanded(child: Text(label, style: AppText.bodyMedium)),
        Text(
          value,
          style: AppText.amountSmall.copyWith(color: AppColors.textPrimary),
        ),
      ],
    );
  }
}

/// Shown while the full number is on screen.
class _RevealNotice extends StatelessWidget {
  const _RevealNotice({required this.secrets, required this.onHide});

  final CardSecrets secrets;
  final VoidCallback onHide;

  @override
  Widget build(BuildContext context) {
    return AppPanel(
      color: AppColors.surfaceRaised,
      padding: const EdgeInsets.symmetric(
        horizontal: AppSpacing.lg,
        vertical: AppSpacing.md,
      ),
      child: Row(
        children: [
          const Icon(
            Icons.timer_outlined,
            size: 16,
            color: AppColors.warning,
          ),
          const SizedBox(width: AppSpacing.md),
          Expanded(
            child: Text(
              'Details hide automatically. Every reveal is logged.',
              style: AppText.bodySmall.copyWith(color: AppColors.warning),
            ),
          ),
          TextButton(
            onPressed: () {
              Clipboard.setData(ClipboardData(text: secrets.pan));
              ScaffoldMessenger.of(context)
                ..hideCurrentSnackBar()
                ..showSnackBar(
                  const SnackBar(content: Text('Card number copied')),
                );
            },
            child: const Text('Copy'),
          ),
        ],
      ),
    );
  }
}

class _CardLoading extends StatelessWidget {
  const _CardLoading();

  @override
  Widget build(BuildContext context) {
    return ListView(
      padding: const EdgeInsets.all(AppSpacing.page),
      children: [
        const SkeletonBox(width: 140, height: 28),
        const SizedBox(height: AppSpacing.xl),
        AspectRatio(
          aspectRatio: AppLayout.cardAspectRatio,
          child: const SkeletonBox(
            width: double.infinity,
            height: double.infinity,
            borderRadius: AppRadius.card,
          ),
        ),
        const SizedBox(height: AppSpacing.xl),
        const SkeletonBox(width: double.infinity, height: 52),
      ],
    );
  }
}

class _CardError extends StatelessWidget {
  const _CardError({required this.error});

  final Object error;

  @override
  Widget build(BuildContext context) {
    return Center(
      child: Padding(
        padding: const EdgeInsets.all(AppSpacing.page),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            const IconWell(icon: Icons.cloud_off_rounded, size: 56),
            const SizedBox(height: AppSpacing.lg),
            Text('Could not load your card', style: AppText.bodyLarge),
            const SizedBox(height: AppSpacing.xs),
            Text(
              error is ApiException
                  ? (error as ApiException).message
                  : 'Please try again.',
              style: AppText.bodySmall,
              textAlign: TextAlign.center,
            ),
          ],
        ),
      ),
    );
  }
}

class _NoCard extends ConsumerStatefulWidget {
  const _NoCard();

  @override
  ConsumerState<_NoCard> createState() => _NoCardState();
}

class _NoCardState extends ConsumerState<_NoCard> {
  bool _busy = false;
  String? _error;

  Future<void> _order() async {
    setState(() {
      _busy = true;
      _error = null;
    });

    try {
      await ref.read(repositoryProvider).issueCard(
            // Issuance is not idempotent by nature — a retried request must
            // not mint a second card, so the key is generated once here and
            // reused for this attempt.
            idempotencyKey:
                'issue-${DateTime.now().microsecondsSinceEpoch}-${identityHashCode(this)}',
          );

      ref.invalidate(cardsProvider);
    } on ApiException catch (error) {
      if (mounted) setState(() => _error = error.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    return Center(
      child: Padding(
        padding: const EdgeInsets.all(AppSpacing.page),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            const IconWell(
              icon: Icons.credit_card_rounded,
              size: 64,
              accent: true,
            ),
            const SizedBox(height: AppSpacing.xl),
            Text('No card yet', style: AppText.titleMedium),
            const SizedBox(height: AppSpacing.sm),
            Text(
              'Order a virtual card to start spending your balance.',
              style: AppText.bodyMedium,
              textAlign: TextAlign.center,
            ),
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
              onPressed: _busy ? null : _order,
              child: _busy
                  ? const SizedBox(
                      width: 20,
                      height: 20,
                      child: CircularProgressIndicator(
                        strokeWidth: 2,
                        color: AppColors.onAccent,
                      ),
                    )
                  : const Text('Order a card'),
            ),
          ],
        ),
      ),
    );
  }
}
