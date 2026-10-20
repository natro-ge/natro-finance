package ge.tuxa.finance.net

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import java.security.KeyPairGenerator
import java.security.KeyStore
import java.security.PrivateKey
import java.security.Signature
import java.security.spec.ECGenParameterSpec

/**
 * The phone's two P-256 keys, made inside the Android Keystore (the private
 * halves never leave its hardware):
 * - the upload key signs every request, in the background;
 * - the login key works only right after a fingerprint, and opens the dashboard.
 */
object Keys {
    private const val UPLOAD = "finance-upload"
    private const val LOGIN = "finance-login"

    private fun store(): KeyStore = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }

    fun exist(): Boolean = store().let { it.containsAlias(UPLOAD) && it.containsAlias(LOGIN) }

    /** Makes fresh keys, replacing any old ones (pairing). */
    fun create() {
        delete()
        generate(UPLOAD, fingerprint = false)
        generate(LOGIN, fingerprint = true)
    }

    fun delete() {
        val ks = store()
        for (a in listOf(UPLOAD, LOGIN)) if (ks.containsAlias(a)) ks.deleteEntry(a)
    }

    private fun generate(alias: String, fingerprint: Boolean) {
        fun spec(strongBox: Boolean) = KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_SIGN)
            .setAlgorithmParameterSpec(ECGenParameterSpec("secp256r1"))
            .setDigests(KeyProperties.DIGEST_SHA256)
            .apply {
                if (fingerprint) {
                    setUserAuthenticationRequired(true)
                    setUserAuthenticationParameters(0, KeyProperties.AUTH_BIOMETRIC_STRONG)
                    setInvalidatedByBiometricEnrollment(true)
                }
                if (strongBox) setIsStrongBoxBacked(true)
            }
            .build()
        val gen = KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, "AndroidKeyStore")
        try {
            gen.initialize(spec(strongBox = true))
            gen.generateKeyPair()
        } catch (e: Exception) {
            // No StrongBox chip: the phone's trusted execution environment is used instead.
            gen.initialize(spec(strongBox = false))
            gen.generateKeyPair()
        }
    }

    /** Base64 SubjectPublicKeyInfo, what the server's pairing expects. */
    fun uploadPublicKey(): String = Signer.b64(store().getCertificate(UPLOAD).publicKey.encoded)
    fun loginPublicKey(): String = Signer.b64(store().getCertificate(LOGIN).publicKey.encoded)

    fun signUpload(data: ByteArray): ByteArray = Signature.getInstance("SHA256withECDSA").run {
        initSign(store().getKey(UPLOAD, null) as PrivateKey)
        update(data)
        sign()
    }

    /**
     * A signature with the login key, to be unlocked by a fingerprint
     * (BiometricPrompt's CryptoObject). Throws KeyPermanentlyInvalidatedException
     * after fingerprints were added or removed: the phone must be paired again.
     */
    fun loginSignature(): Signature = Signature.getInstance("SHA256withECDSA").apply {
        initSign(store().getKey(LOGIN, null) as PrivateKey)
    }
}
