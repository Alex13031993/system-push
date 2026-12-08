// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyInfo;
import android.security.keystore.KeyProperties;

import java.security.KeyFactory;
import java.security.KeyPairGenerator;
import java.security.KeyStore;
import java.security.MessageDigest;
import java.security.PrivateKey;
import java.security.Signature;
import java.security.interfaces.ECPublicKey;
import java.security.spec.ECGenParameterSpec;

/** AndroidKeyStore implementation of the device-wide Protocol v2 signing identity. */
final class AndroidKeyStorePushDeviceIdentity implements PushDeviceIdentity {
    static final String KEY_ALIAS = "com.android.server.push.device_identity.p256.v1";

    private static final String PROVIDER = "AndroidKeyStore";
    private static final String CURVE = "secp256r1";

    @Override
    public boolean exists() throws Exception {
        return keyStore().containsAlias(KEY_ALIAS);
    }

    @Override
    public PublicIdentity generate() throws Exception {
        if (exists()) {
            return load();
        }
        KeyPairGenerator generator = KeyPairGenerator.getInstance(
                KeyProperties.KEY_ALGORITHM_EC, PROVIDER);
        generator.initialize(new KeyGenParameterSpec.Builder(
                KEY_ALIAS, KeyProperties.PURPOSE_SIGN)
                .setAlgorithmParameterSpec(new ECGenParameterSpec(CURVE))
                .setDigests(KeyProperties.DIGEST_SHA256)
                .setUserAuthenticationRequired(false)
                .setUnlockedDeviceRequired(false)
                .build());
        generator.generateKeyPair();
        return load();
    }

    @Override
    public PublicIdentity load() throws Exception {
        KeyStore.Entry entry = keyStore().getEntry(KEY_ALIAS, null);
        if (!(entry instanceof KeyStore.PrivateKeyEntry)) {
            throw new IllegalStateException("device identity key is missing or has wrong type");
        }
        KeyStore.PrivateKeyEntry privateEntry = (KeyStore.PrivateKeyEntry) entry;
        PrivateKey privateKey = privateEntry.getPrivateKey();
        if (!"EC".equalsIgnoreCase(privateKey.getAlgorithm())
                || privateKey.getEncoded() != null || privateKey.getFormat() != null) {
            throw new IllegalStateException("device private key is exportable or incompatible");
        }
        if (!(privateEntry.getCertificate().getPublicKey() instanceof ECPublicKey)) {
            throw new IllegalStateException("device public key is not EC");
        }
        ECPublicKey publicKey = (ECPublicKey) privateEntry.getCertificate().getPublicKey();
        byte[] spki = publicKey.getEncoded();
        if (!"X.509".equalsIgnoreCase(publicKey.getFormat()) || spki == null
                || publicKey.getParams().getCurve().getField().getFieldSize() != 256) {
            throw new IllegalStateException("device public key is not P-256 SPKI");
        }
        KeyInfo keyInfo = KeyFactory.getInstance("EC", PROVIDER)
                .getKeySpec(privateKey, KeyInfo.class);
        validateKeyInfo(keyInfo);
        return new PublicIdentity(spki, sha256Hex(spki), securityLevel(keyInfo));
    }

    @Override
    public byte[] sign(byte[] challenge) throws Exception {
        if (challenge == null || challenge.length < MIN_CHALLENGE_BYTES
                || challenge.length > MAX_CHALLENGE_BYTES) {
            throw new IllegalArgumentException("challenge length is outside supported bounds");
        }
        KeyStore.Entry entry = keyStore().getEntry(KEY_ALIAS, null);
        if (!(entry instanceof KeyStore.PrivateKeyEntry)) {
            throw new IllegalStateException("device identity key is missing or has wrong type");
        }
        KeyStore.PrivateKeyEntry privateEntry = (KeyStore.PrivateKeyEntry) entry;
        Signature signer = Signature.getInstance("SHA256withECDSA");
        signer.initSign(privateEntry.getPrivateKey());
        signer.update(challenge);
        return signer.sign();
    }

    private static void validateKeyInfo(KeyInfo info) {
        if (info.getKeySize() != 256
                || (info.getPurposes() & KeyProperties.PURPOSE_SIGN) == 0
                || info.isUserAuthenticationRequired()
                || info.isUnlockedDeviceRequired()) {
            throw new IllegalStateException("device key authorization is incompatible");
        }
        boolean sha256 = false;
        for (String digest : info.getDigests()) {
            sha256 |= KeyProperties.DIGEST_SHA256.equals(digest);
        }
        if (!sha256) throw new IllegalStateException("device key does not authorize SHA-256");
    }

    private static SecurityLevel securityLevel(KeyInfo info) {
        switch (info.getSecurityLevel()) {
            case KeyProperties.SECURITY_LEVEL_SOFTWARE:
                return SecurityLevel.SOFTWARE;
            case KeyProperties.SECURITY_LEVEL_TRUSTED_ENVIRONMENT:
                return SecurityLevel.TRUSTED_ENVIRONMENT;
            case KeyProperties.SECURITY_LEVEL_STRONGBOX:
                return SecurityLevel.STRONGBOX;
            case KeyProperties.SECURITY_LEVEL_UNKNOWN_SECURE:
                return SecurityLevel.UNKNOWN_SECURE;
            default:
                return SecurityLevel.UNKNOWN;
        }
    }

    private static KeyStore keyStore() throws Exception {
        KeyStore store = KeyStore.getInstance(PROVIDER);
        store.load(null);
        return store;
    }

    static String sha256Hex(byte[] value) throws Exception {
        byte[] digest = MessageDigest.getInstance("SHA-256").digest(value);
        StringBuilder result = new StringBuilder(digest.length * 2);
        for (byte item : digest) result.append(String.format("%02x", item & 0xff));
        return result.toString();
    }
}
