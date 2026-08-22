import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../data/api_client.dart';
import '../../design/components/surfaces.dart';
import '../../design/tokens.dart';
import '../../state/providers.dart';

/// Sign-in and sign-up.
///
/// One screen with a mode toggle rather than two: the fields are nearly
/// identical, and a user who taps the wrong one should not lose what they
/// have already typed.
class WelcomeScreen extends ConsumerStatefulWidget {
  const WelcomeScreen({this.message, super.key});

  /// Explains an involuntary sign-out, e.g. after the session was revoked.
  final String? message;

  @override
  ConsumerState<WelcomeScreen> createState() => _WelcomeScreenState();
}

class _WelcomeScreenState extends ConsumerState<WelcomeScreen> {
  final _formKey = GlobalKey<FormState>();
  final _email = TextEditingController();
  final _password = TextEditingController();
  final _name = TextEditingController();

  bool _register = false;
  bool _busy = false;
  bool _obscure = true;
  String? _error;

  @override
  void dispose() {
    _email.dispose();
    _password.dispose();
    _name.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return AmbientBackground(
      child: Scaffold(
        backgroundColor: Colors.transparent,
        body: SafeArea(
          child: Center(
            child: SingleChildScrollView(
              padding: const EdgeInsets.all(AppSpacing.page),
              child: ConstrainedBox(
                constraints: const BoxConstraints(
                  maxWidth: AppLayout.maxContentWidth,
                ),
                child: Form(
                  key: _formKey,
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      const _Logo(),
                      const SizedBox(height: AppSpacing.xxl),

                      Text(
                        _register ? 'Create your account' : 'Welcome back',
                        style: AppText.titleLarge,
                      ),
                      const SizedBox(height: AppSpacing.xs),
                      Text(
                        _register
                            ? 'Hold USDC and USDT. Spend anywhere.'
                            : 'Sign in to your account.',
                        style: AppText.bodyMedium,
                      ),

                      if (widget.message != null) ...[
                        const SizedBox(height: AppSpacing.lg),
                        _Banner(text: widget.message!, danger: false),
                      ],
                      if (_error != null) ...[
                        const SizedBox(height: AppSpacing.lg),
                        _Banner(text: _error!, danger: true),
                      ],

                      const SizedBox(height: AppSpacing.xxl),

                      if (_register) ...[
                        TextFormField(
                          controller: _name,
                          textInputAction: TextInputAction.next,
                          decoration: const InputDecoration(labelText: 'Name'),
                          style: AppText.bodyLarge,
                        ),
                        const SizedBox(height: AppSpacing.lg),
                      ],

                      TextFormField(
                        controller: _email,
                        keyboardType: TextInputType.emailAddress,
                        autocorrect: false,
                        textInputAction: TextInputAction.next,
                        decoration: const InputDecoration(labelText: 'Email'),
                        style: AppText.bodyLarge,
                        validator: (value) {
                          final text = value?.trim() ?? '';
                          if (text.isEmpty) return 'Enter your email';
                          if (!text.contains('@') || !text.contains('.')) {
                            return 'That does not look like an email';
                          }
                          return null;
                        },
                      ),
                      const SizedBox(height: AppSpacing.lg),

                      TextFormField(
                        controller: _password,
                        obscureText: _obscure,
                        textInputAction: TextInputAction.done,
                        onFieldSubmitted: (_) => _submit(),
                        style: AppText.bodyLarge,
                        decoration: InputDecoration(
                          labelText: 'Password',
                          suffixIcon: IconButton(
                            icon: Icon(
                              _obscure
                                  ? Icons.visibility_outlined
                                  : Icons.visibility_off_outlined,
                              size: 20,
                              color: AppColors.textTertiary,
                            ),
                            onPressed: () =>
                                setState(() => _obscure = !_obscure),
                          ),
                        ),
                        validator: (value) {
                          final text = value ?? '';
                          if (text.isEmpty) return 'Enter your password';
                          // Only enforced on sign-up: an existing account may
                          // hold a password created under older rules, and
                          // rejecting it here would lock the user out.
                          if (_register && text.length < 12) {
                            return 'Use at least 12 characters';
                          }
                          return null;
                        },
                      ),

                      const SizedBox(height: AppSpacing.xxl),

                      FilledButton(
                        onPressed: _busy ? null : _submit,
                        child: _busy
                            ? const SizedBox(
                                width: 20,
                                height: 20,
                                child: CircularProgressIndicator(
                                  strokeWidth: 2,
                                  color: AppColors.onAccent,
                                ),
                              )
                            : Text(_register ? 'Create account' : 'Sign in'),
                      ),

                      const SizedBox(height: AppSpacing.lg),

                      TextButton(
                        onPressed: _busy
                            ? null
                            : () => setState(() {
                                  _register = !_register;
                                  _error = null;
                                }),
                        child: Text(
                          _register
                              ? 'I already have an account'
                              : 'Create a new account',
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }

  Future<void> _submit() async {
    if (!(_formKey.currentState?.validate() ?? false)) return;

    setState(() {
      _busy = true;
      _error = null;
    });

    try {
      final auth = ref.read(authProvider.notifier);
      final email = _email.text.trim();

      if (_register) {
        final parts = _name.text.trim().split(RegExp(r'\s+'));
        await auth.register(
          email: email,
          password: _password.text,
          firstName: parts.isNotEmpty ? parts.first : null,
          lastName: parts.length > 1 ? parts.sublist(1).join(' ') : null,
        );
      } else {
        await auth.login(email: email, password: _password.text);
      }
    } on ApiException catch (error) {
      // The server's message is written to be shown as-is.
      if (mounted) setState(() => _error = error.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }
}

class _Logo extends StatelessWidget {
  const _Logo();

  @override
  Widget build(BuildContext context) {
    return Row(
      mainAxisAlignment: MainAxisAlignment.center,
      children: [
        Container(
          width: 44,
          height: 44,
          decoration: BoxDecoration(
            gradient: AppColors.cardGradient,
            borderRadius: BorderRadius.circular(AppRadius.md),
            boxShadow: AppShadow.accentGlow,
          ),
          alignment: Alignment.center,
          child: const Icon(
            Icons.bolt_rounded,
            size: 24,
            color: AppColors.onAccent,
          ),
        ),
        const SizedBox(width: AppSpacing.md),
        Text(
          'CryptoCard',
          style: AppText.titleLarge.copyWith(letterSpacing: -0.6),
        ),
      ],
    );
  }
}

class _Banner extends StatelessWidget {
  const _Banner({required this.text, required this.danger});

  final String text;
  final bool danger;

  @override
  Widget build(BuildContext context) {
    final color = danger ? AppColors.danger : AppColors.warning;

    return Container(
      padding: const EdgeInsets.all(AppSpacing.md),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.10),
        borderRadius: AppRadius.row,
        border: Border.all(color: color.withValues(alpha: 0.35)),
      ),
      child: Row(
        children: [
          Icon(
            danger ? Icons.error_outline_rounded : Icons.info_outline_rounded,
            size: 18,
            color: color,
          ),
          const SizedBox(width: AppSpacing.md),
          Expanded(
            child: Text(text, style: AppText.bodySmall.copyWith(color: color)),
          ),
        ],
      ),
    );
  }
}
