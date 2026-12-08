// SPDX-License-Identifier: Apache-2.0

package org.systempush.sdk;
/** Stable diagnostic code; never includes grants, keys, payload or authentication material. */
public final class PushException extends RuntimeException {
    public final String code;
    public PushException(String code){super(code);this.code=code;}
    public PushException(String code,Throwable cause){super(code,cause);this.code=code;}
}
