// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;
import org.junit.*;import org.junit.runner.RunWith;import org.robolectric.RobolectricTestRunner;import org.robolectric.annotation.Config;
import static org.junit.Assert.*;
@RunWith(RobolectricTestRunner.class) @Config(sdk=35,manifest=Config.NONE)
public class ProductIdentityTest {
 static final String FP="a".repeat(64);
 static class Key implements PushDeviceIdentity {boolean exists;int generated,signed;public boolean exists(){return exists;}public PublicIdentity generate(){generated++;exists=true;return load();}public PublicIdentity load(){return new PublicIdentity(new byte[]{1},FP,SecurityLevel.SOFTWARE);}public byte[] sign(byte[] nonce){signed++;return nonce.clone();}}
 static class Journal implements PushProvisioningStore {PushProvisioningState state;public PushProvisioningState load(){return state;}public void commit(PushProvisioningState s){state=s;}}
 @Test public void freshIdentityRetainsKeyAcrossRestartAndAssignment()throws Exception{Key k=new Key();Journal j=new Journal();PushDeviceIdentityController c=new PushDeviceIdentityController(k,j);assertEquals(PushDeviceIdentityController.Result.AWAITING_REGISTRATION,c.initialize());assertEquals(1,k.generated);assertTrue(c.isFreshProductIdentity());assertEquals(32,c.signEnrollmentChallenge(new byte[32]).length);c.completeProvisioning("dev_product",FP);assertEquals("dev_product",c.getAssignedDeviceId());PushDeviceIdentityController next=new PushDeviceIdentityController(k,j);assertEquals(PushDeviceIdentityController.Result.DEVICE_ID_ASSIGNED,next.initialize());assertEquals(1,k.generated);assertFalse(next.isFreshProductIdentity());assertThrows(Exception.class,()->next.completeProvisioning("dev_other",FP));assertEquals("dev_product",next.getAssignedDeviceId());}
 @Test public void orphanKeyNeverBecomesNewDevice(){Key k=new Key();k.exists=true;Journal j=new Journal();PushDeviceIdentityController c=new PushDeviceIdentityController(k,j);assertEquals(PushDeviceIdentityController.Result.RECOVERY_REQUIRED,c.initialize());assertEquals(0,k.generated);assertNull(j.state);}
 @Test public void historicalAwaitingIdentityCannotResetUnknownStream()throws Exception{Key k=new Key();k.exists=true;Journal j=new Journal();j.state=new PushProvisioningState(1,2,AndroidKeyStorePushDeviceIdentity.KEY_ALIAS,PushProvisioningState.LocalStatus.AWAITING_REGISTRATION,FP,null);PushDeviceIdentityController c=new PushDeviceIdentityController(k,j);assertFalse(c.isFreshProductIdentity());assertThrows(Exception.class,()->c.signEnrollmentChallenge(new byte[32]));assertEquals(0,k.signed);}
 @Test public void historicalGeneratingMarkerCannotQualifyOldKeyAsFresh(){Key k=new Key();k.exists=true;Journal j=new Journal();j.state=new PushProvisioningState(1,2,AndroidKeyStorePushDeviceIdentity.KEY_ALIAS,PushProvisioningState.LocalStatus.GENERATING,null,null);PushProvisioningState before=j.state;PushDeviceIdentityController c=new PushDeviceIdentityController(k,j);assertEquals(PushDeviceIdentityController.Result.RECOVERY_REQUIRED,c.initialize());assertSame(before,j.state);assertEquals(0,k.generated);}

}
