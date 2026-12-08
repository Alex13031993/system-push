// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.os.Environment;
import android.os.FileUtils;
import android.os.UserHandle;
import android.util.AtomicFile;

import java.io.DataInputStream;
import java.io.DataOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;

/** Synchronous device-encrypted persistence for the non-secret provisioning record. */
final class DeviceProtectedPushProvisioningStore implements PushProvisioningStore {
    private static final String FILE_NAME = "pushservice-provisioning-state";
    private static final int FILE_MODE = 0600;

    private final AtomicFile mFile;

    DeviceProtectedPushProvisioningStore() {
        this(new File(Environment.getDataSystemDeDirectory(UserHandle.USER_SYSTEM), FILE_NAME));
    }

    DeviceProtectedPushProvisioningStore(File file) {
        mFile = new AtomicFile(file, "push-provisioning-state");
    }

    @Override
    public PushProvisioningState load() throws IOException {
        if (!mFile.exists()) return null;
        try (DataInputStream input = new DataInputStream(mFile.openRead())) {
            PushProvisioningState state = new PushProvisioningState(
                    input.readInt(), input.readInt(), input.readUTF(),
                    PushProvisioningState.LocalStatus.valueOf(input.readUTF()),
                    readOptional(input), readOptional(input));
            if (input.read() != -1) {
                throw new IllegalStateException("trailing push provisioning state data");
            }
            return state;
        } catch (IllegalArgumentException | IllegalStateException error) {
            throw new IllegalStateException("corrupt push provisioning state", error);
        }
    }

    @Override
    public void commit(PushProvisioningState state) throws IOException {
        FileOutputStream output = null;
        try {
            output = mFile.startWrite();
            if (FileUtils.setPermissions(output.getFD(), FILE_MODE, -1, -1) != 0) {
                throw new IOException("cannot secure push provisioning state");
            }
            DataOutputStream data = new DataOutputStream(output);
            data.writeInt(state.stateSchemaVersion);
            data.writeInt(state.protocolVersion);
            data.writeUTF(state.keyAlias);
            data.writeUTF(state.localStatus.name());
            writeOptional(data, state.spkiSha256);
            writeOptional(data, state.deviceId);
            data.flush();
            mFile.finishWrite(output);
        } catch (IOException | RuntimeException error) {
            if (output != null) mFile.failWrite(output);
            throw error;
        }
    }

    private static String readOptional(DataInputStream input) throws IOException {
        return input.readBoolean() ? input.readUTF() : null;
    }

    private static void writeOptional(DataOutputStream output, String value) throws IOException {
        output.writeBoolean(value != null);
        if (value != null) output.writeUTF(value);
    }
}
