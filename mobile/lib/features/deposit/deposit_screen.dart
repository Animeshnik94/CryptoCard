import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:qr_flutter/qr_flutter.dart';

import '../../data/api_client.dart';
import '../../data/models.dart';
import '../../design/components/surfaces.dart';
import '../../design/tokens.dart';
import '../../state/providers.dart';

/// Receive crypto.
///
/// The whole screen is built around one risk: sending the wrong asset, or the
/// right asset on the wrong chain, destroys the funds irrecoverably. So the
/// asset and network are picked *before* an address is ever shown, the warning
/// is a first-class element rather than fine print, and the address cannot be
/// copied without the network being visible next to it.
class DepositScreen extends ConsumerStatefulWidget {
  const DepositScreen({super.key});

  @override
  ConsumerState<DepositScreen> createState() => _DepositScreenState();
}

class _DepositScreenState extends ConsumerState<DepositScreen> {
  static const _assets = ['USDC', 'USDT'];

  /// Which chains carry which asset. This mirrors the server's own table —
  /// the server refuses an unsupported pairing regardless, but offering it in
  /// the UI and then rejecting it would be a poor way to find out.
  static const _networks = {
    'USDC': [
      (id: 'ethereum', name: 'Ethereum'),
      (id: 'polygon', name: 'Polygon'),
      (id: 'arbitrum', name: 'Arbitrum One'),
      (id: 'base', name: 'Base'),
      (id: 'solana', name: 'Solana'),
    ],
    'USDT': [
      (id: 'ethereum', name: 'Ethereum'),
      (id: 'polygon', name: 'Polygon'),
      (id: 'arbitrum', name: 'Arbitrum One'),
      (id: 'tron', name: 'Tron'),
      (id: 'solana', name: 'Solana'),
    ],
  };

  String _asset = 'USDC';
  String _network = 'ethereum';

  DepositAddress? _address;
  bool _loading = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    // Fetch straight away for the default pair, so the common case is one
    // screen with no interaction.
    WidgetsBinding.instance.addPostFrameCallback((_) => _fetch());
  }

  List<({String id, String name})> get _availableNetworks =>
      _networks[_asset] ?? const [];

  Future<void> _fetch() async {
    setState(() {
      _loading = true;
      _error = null;
      _address = null;
    });

    try {
      final address = await ref
          .read(repositoryProvider)
          .depositAddress(asset: _asset, network: _network);
      if (mounted) setState(() => _address = address);
    } on ApiException catch (error) {
      if (mounted) setState(() => _error = error.message);
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  void _selectAsset(String asset) {
    if (asset == _asset) return;

    setState(() {
      _asset = asset;
      // The current chain may not carry the new asset. Falling back to the
      // first supported one keeps the pair valid at all times.
      final supported = _networks[asset] ?? const [];
      if (!supported.any((n) => n.id == _network)) {
        _network = supported.first.id;
      }
    });
    _fetch();
  }

  void _selectNetwork(String network) {
    if (network == _network) return;
    setState(() => _network = network);
    _fetch();
  }

  @override
  Widget build(BuildContext context) {
    return AmbientBackground(
      child: Scaffold(
        backgroundColor: Colors.transparent,
        appBar: AppBar(title: const Text('Deposit')),
        body: ListView(
          padding: const EdgeInsets.fromLTRB(
            AppSpacing.page,
            AppSpacing.sm,
            AppSpacing.page,
            AppSpacing.giant,
          ),
          children: [
            Text('ASSET', style: AppText.overline),
            const SizedBox(height: AppSpacing.md),
            Row(
              children: [
                for (final asset in _assets) ...[
                  AppChip(
                    label: asset,
                    selected: _asset == asset,
                    onTap: () => _selectAsset(asset),
                  ),
                  const SizedBox(width: AppSpacing.sm),
                ],
              ],
            ),

            const SizedBox(height: AppSpacing.xl),
            Text('NETWORK', style: AppText.overline),
            const SizedBox(height: AppSpacing.md),
            Wrap(
              spacing: AppSpacing.sm,
              runSpacing: AppSpacing.sm,
              children: [
                for (final network in _availableNetworks)
                  AppChip(
                    label: network.name,
                    selected: _network == network.id,
                    onTap: () => _selectNetwork(network.id),
                  ),
              ],
            ),

            const SizedBox(height: AppSpacing.xl),

            if (_loading)
              const Center(
                child: Padding(
                  padding: EdgeInsets.all(AppSpacing.giant),
                  child: SizedBox(
                    width: 24,
                    height: 24,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  ),
                ),
              )
            else if (_error != null)
              _ErrorPanel(message: _error!, onRetry: _fetch)
            else if (_address != null)
              _AddressBlock(address: _address!),
          ],
        ),
      ),
    );
  }
}

class _AddressBlock extends StatelessWidget {
  const _AddressBlock({required this.address});

  final DepositAddress address;

  @override
  Widget build(BuildContext context) {
    return Column(
      children: [
        // The QR is the primary affordance: scanning cannot mistype an
        // address, and a mistyped crypto address means the money is gone.
        Container(
          padding: const EdgeInsets.all(AppSpacing.lg),
          decoration: BoxDecoration(
            color: AppColors.textPrimary,
            borderRadius: AppRadius.card,
          ),
          child: QrImageView(
            data: address.address,
            size: 200,
            backgroundColor: AppColors.textPrimary,
            eyeStyle: const QrEyeStyle(
              eyeShape: QrEyeShape.square,
              color: AppColors.background,
            ),
            dataModuleStyle: const QrDataModuleStyle(
              dataModuleShape: QrDataModuleShape.square,
              color: AppColors.background,
            ),
          ),
        ),

        const SizedBox(height: AppSpacing.xl),

        AppPanel(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Text('${address.asset} · ${address.networkName}',
                      style: AppText.label),
                  const Spacer(),
                  Text(
                    '${address.minConfirmations} confirmations',
                    style: AppText.bodySmall,
                  ),
                ],
              ),
              const SizedBox(height: AppSpacing.md),
              SelectableText(
                address.address,
                style: AppText.cardMeta.copyWith(
                  fontSize: 13,
                  color: AppColors.textPrimary,
                  height: 1.5,
                ),
              ),
            ],
          ),
        ),

        const SizedBox(height: AppSpacing.md),

        Row(
          children: [
            Expanded(
              child: OutlinedButton.icon(
                onPressed: () {
                  Clipboard.setData(ClipboardData(text: address.address));
                  ScaffoldMessenger.of(context)
                    ..hideCurrentSnackBar()
                    ..showSnackBar(
                      SnackBar(
                        content: Text(
                          'Address copied — ${address.asset} on '
                          '${address.networkName} only',
                        ),
                      ),
                    );
                },
                icon: const Icon(Icons.copy_rounded, size: 18),
                label: const Text('Copy address'),
              ),
            ),
          ],
        ),

        const SizedBox(height: AppSpacing.xl),

        // Not fine print. This is the one mistake on this screen that cannot
        // be undone, so it gets the visual weight of a real warning.
        Container(
          padding: const EdgeInsets.all(AppSpacing.lg),
          decoration: BoxDecoration(
            color: AppColors.danger.withValues(alpha: 0.08),
            borderRadius: AppRadius.panel,
            border: Border.all(color: AppColors.danger.withValues(alpha: 0.3)),
          ),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const Icon(
                Icons.warning_amber_rounded,
                size: 20,
                color: AppColors.danger,
              ),
              const SizedBox(width: AppSpacing.md),
              Expanded(
                child: Text(
                  address.warning.isNotEmpty
                      ? address.warning
                      : 'Send only ${address.asset} on ${address.networkName} '
                          'to this address. Anything else will be lost '
                          'permanently.',
                  style: AppText.bodyMedium.copyWith(
                    color: AppColors.danger,
                    height: 1.45,
                  ),
                ),
              ),
            ],
          ),
        ),
      ],
    );
  }
}

class _ErrorPanel extends StatelessWidget {
  const _ErrorPanel({required this.message, required this.onRetry});

  final String message;
  final VoidCallback onRetry;

  @override
  Widget build(BuildContext context) {
    return AppPanel(
      padding: const EdgeInsets.all(AppSpacing.xl),
      child: Column(
        children: [
          const IconWell(icon: Icons.error_outline_rounded, size: 44),
          const SizedBox(height: AppSpacing.lg),
          Text(message, style: AppText.bodyMedium, textAlign: TextAlign.center),
          const SizedBox(height: AppSpacing.lg),
          OutlinedButton(onPressed: onRetry, child: const Text('Try again')),
        ],
      ),
    );
  }
}
