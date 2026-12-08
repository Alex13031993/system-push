// SPDX-License-Identifier: Apache-2.0

package org.systempush.gradle
import org.gradle.api.*
import org.gradle.api.file.*
import org.gradle.api.provider.Property
import org.gradle.api.tasks.*
import groovy.json.JsonSlurper

abstract class GenerateSystemPush extends DefaultTask {
    @InputFile @PathSensitive(PathSensitivity.RELATIVE) abstract RegularFileProperty getConfiguration()
    @Input abstract Property<String> getApplicationPackage()
    @OutputDirectory abstract DirectoryProperty getOutput()
    @TaskAction void generate() {
        File source=configuration.get().asFile
        if(source.length()>16384)throw new GradleException('system-push.json exceeds16KiB')
        def c=new JsonSlurper().parse(source)
        if(c.keySet()!=['config_version','project','application','service','enrollment','transport_policy'] as Set)throw new GradleException('Unknown or missing public configuration fields')
        if(c.config_version!=1||c.service.api_version!=2)throw new GradleException('Unsupported configuration version')
        if(c.application.package_name!=applicationPackage.get())throw new GradleException('system-push package does not match variant applicationId')
        if(!(c.application.signing_cert_sha256==~/[a-f0-9]{64}/))throw new GradleException('Certificate fingerprint required')
        for(value in [c.project.project_id,c.application.application_id,c.service.provider_id])if(!(value==~/[A-Za-z0-9_-]{1,128}/))throw new GradleException('Invalid identifier')
        URI uri=new URI(c.enrollment.endpoint as String)
        if(uri.scheme!='https'||!uri.host||uri.userInfo||uri.fragment||uri.query)throw new GradleException('Grant endpoint must be HTTPS without credentials')
        def allowed=c.transport_policy.allowed
        if(!(allowed instanceof List)||allowed.isEmpty()||allowed.size()>3||allowed.toSet().size()!=allowed.size()||!allowed.every{it in ['native','companion','gms_bridge']}||!(c.transport_policy.preferred in allowed)||(!c.transport_policy.allow_google_fallback&&c.transport_policy.preferred=='gms_bridge'))throw new GradleException('Invalid provider policy')
        // Exact nested keys prevent credentials/device identifiers being bundled accidentally.
        [project:['project_id'],application:['application_id','package_name','signing_cert_sha256'],service:['provider_id','api_version'],enrollment:['endpoint'],transport_policy:['allowed','preferred','allow_google_fallback']].each{k,v->if(c[k].keySet()!=v as Set)throw new GradleException('Unknown nested configuration member')}
        File dir=output.get().asFile;dir.mkdirs();new File(dir,'system-push.json').text=groovy.json.JsonOutput.prettyPrint(groovy.json.JsonOutput.toJson(c))
    }
}
class SystemPushPlugin implements Plugin<Project> {
    void apply(Project p) {
        def file=p.objects.fileProperty();file.convention(p.layout.projectDirectory.file('system-push.json'))
        p.extensions.add('systemPush',file)
        p.plugins.withId('com.android.application') {
            def components=p.extensions.getByName('androidComponents')
            components.onVariants(components.selector().all()) { variant ->
                def task=p.tasks.register('generate'+variant.name.capitalize()+'SystemPush',GenerateSystemPush) { configuration.set(file);applicationPackage.set(variant.applicationId);output.set(p.layout.buildDirectory.dir('generated/system-push/'+variant.name)) }
                variant.sources.assets.addGeneratedSourceDirectory(task) { it.output }
            }
        }
    }
}
