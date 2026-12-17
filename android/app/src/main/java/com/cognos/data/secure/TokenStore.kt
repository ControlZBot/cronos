package com.cognos.data.secure

import android.content.Context
import android.content.SharedPreferences
import android.os.Build
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * Bearer-token storage: Android Keystore AES-GCM encrypted SharedPreferences.
 *
 * The token authenticates the native client to the loopback daemon. It is
 * never logged and never leaves the device except as the Authorization
 * header to the loopback base URL (or an explicitly configured external
 * daemon). Falls back to plain private prefs only if the Keystore is
 * unavailable (very old/broken devices) — still app-private, MODE_PRIVATE.
 */
class TokenStore(context: Context) {
    private val prefs: SharedPreferences =
        context.applicationContext.getSharedPreferences(PREFS, Context.MODE_PRIVATE)

    @Synchronized
    fun get(): String {
        val stored = prefs.getString(KEY_TOKEN, null) ?: return ""
        if (stored.startsWith(PREFIX_ENC)) return decrypt(stored) ?: ""
        // Legacy/plain value (pre-Keystore installs): migrate on next set.
        return stored
    }

    @Synchronized
    fun set(token: String) {
        val t = token.trim()
        if (t.isEmpty()) {
            clear()
            return
        }
        val enc = encrypt(t)
        prefs.edit()
            .putString(KEY_TOKEN, enc ?: t)
            .apply()
    }

    @Synchronized
    fun clear() {
        prefs.edit().remove(KEY_TOKEN).apply()
    }

    fun hasToken(): Boolean = get().isNotEmpty()

    private fun encrypt(plain: String): String? = try {
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.ENCRYPT_MODE, key())
        val iv = cipher.iv
        val ct = cipher.doFinal(plain.toByteArray(Charsets.UTF_8))
        PREFIX_ENC + Base64.encodeToString(iv, Base64.NO_WRAP) + ":" +
            Base64.encodeToString(ct, Base64.NO_WRAP)
    } catch (_: Exception) {
        null
    }

    private fun decrypt(stored: String): String? = try {
        val body = stored.removePrefix(PREFIX_ENC)
        val sep = body.indexOf(':')
        if (sep <= 0) return null
        val iv = Base64.decode(body.substring(0, sep), Base64.NO_WRAP)
        val ct = Base64.decode(body.substring(sep + 1), Base64.NO_WRAP)
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, iv))
        String(cipher.doFinal(ct), Charsets.UTF_8)
    } catch (_: Exception) {
        null
    }

    private fun key(): SecretKey {
        val ks = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (ks.getEntry(ALIAS, null) as? KeyStore.SecretKeyEntry)?.let { return it.secretKey }
        val gen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        val spec = KeyGenParameterSpec.Builder(
            ALIAS,
            KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT,
        )
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .setKeySize(256)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            spec.setUnlockedDeviceRequired(false)
        }
        gen.init(spec.build())
        return gen.generateKey()
    }

    companion object {
        private const val PREFS = "cognos_secure"
        private const val KEY_TOKEN = "daemon_token"
        private const val ALIAS = "cognos_daemon_token"
        private const val PREFIX_ENC = "enc1:"
        private const val TRANSFORMATION = "AES/GCM/NoPadding"
    }
}
