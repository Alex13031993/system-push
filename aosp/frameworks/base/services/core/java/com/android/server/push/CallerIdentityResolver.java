// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

interface CallerIdentityResolver {
    CallerIdentity resolve(int callingUid, String requestedPackage);
}
