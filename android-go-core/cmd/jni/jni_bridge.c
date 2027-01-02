#include <jni.h>
#include <pthread.h>
#include <stdlib.h>

extern char* vora_go_start_tunnel(int tunFd, char* cfgC, char* dirC);
extern void vora_go_stop_tunnel(void);
extern char* vora_go_get_status_json(void);
extern char* vora_go_scan_warp_endpoints(char* dirC, int maxCandidates);
extern char* vora_go_attach_psiphon_tun(int tunFd, int mtu, int psiphonPort);

static JavaVM *g_vm = NULL;
static pthread_mutex_t g_mu = PTHREAD_MUTEX_INITIALIZER;
static jobject g_vpn_service = NULL;
static jmethodID g_protect_mid = NULL;

JNIEXPORT jint JNICALL JNI_OnLoad(JavaVM *vm, void *reserved) {
    (void)reserved;
    g_vm = vm;
    return JNI_VERSION_1_6;
}

static void set_vpn_service(JNIEnv *env, jobject vpnService) {
    pthread_mutex_lock(&g_mu);
    if (g_vpn_service != NULL) {
        (*env)->DeleteGlobalRef(env, g_vpn_service);
        g_vpn_service = NULL;
        g_protect_mid = NULL;
    }
    if (vpnService != NULL) {
        g_vpn_service = (*env)->NewGlobalRef(env, vpnService);
        jclass cls = (*env)->GetObjectClass(env, vpnService);
        if (cls != NULL) {
            g_protect_mid = (*env)->GetMethodID(env, cls, "protect", "(I)Z");
            (*env)->DeleteLocalRef(env, cls);
        }
    }
    pthread_mutex_unlock(&g_mu);
}

static void clear_vpn_service(JNIEnv *env) {
    pthread_mutex_lock(&g_mu);
    if (g_vpn_service != NULL) {
        (*env)->DeleteGlobalRef(env, g_vpn_service);
        g_vpn_service = NULL;
        g_protect_mid = NULL;
    }
    pthread_mutex_unlock(&g_mu);
}

int vora_jni_protect_fd(int fd) {
    pthread_mutex_lock(&g_mu);
    JavaVM *vm = g_vm;
    jobject svc = g_vpn_service;
    jmethodID mid = g_protect_mid;
    if (vm == NULL || svc == NULL || mid == NULL) {
        pthread_mutex_unlock(&g_mu);
        return 0;
    }
    JNIEnv *env = NULL;
    int detached = 0;
    jint envRes = (*vm)->GetEnv(vm, (void **)&env, JNI_VERSION_1_6);
    if (envRes == JNI_EDETACHED) {
        if ((*vm)->AttachCurrentThread(vm, &env, NULL) != 0 || env == NULL) {
            pthread_mutex_unlock(&g_mu);
            return 0;
        }
        detached = 1;
    } else if (envRes != JNI_OK || env == NULL) {
        pthread_mutex_unlock(&g_mu);
        return 0;
    }

    jboolean ok = (*env)->CallBooleanMethod(env, svc, mid, (jint)fd);
    if ((*env)->ExceptionCheck(env)) {
        (*env)->ExceptionClear(env);
        ok = JNI_FALSE;
    }
    if (detached) {
        (*vm)->DetachCurrentThread(vm);
    }
    pthread_mutex_unlock(&g_mu);
    return ok == JNI_TRUE ? 1 : 0;
}

JNIEXPORT jstring JNICALL
Java_io_github_georgexie2333_usque_VoraGoEngine_nativeStartTunnel(
    JNIEnv *env,
    jclass clazz,
    jint tunFd,
    jstring configJson,
    jstring configDir,
    jobject vpnService) {
    (void)clazz;
    set_vpn_service(env, vpnService);

    const char *cfg = configJson ? (*env)->GetStringUTFChars(env, configJson, NULL) : "{}";
    const char *dir = configDir ? (*env)->GetStringUTFChars(env, configDir, NULL) : "";

    char *res = vora_go_start_tunnel((int)tunFd, (char *)cfg, (char *)dir);

    if (configJson && cfg) (*env)->ReleaseStringUTFChars(env, configJson, cfg);
    if (configDir && dir) (*env)->ReleaseStringUTFChars(env, configDir, dir);

    jstring out = (*env)->NewStringUTF(env, res ? res : "{\"state\":\"error\",\"error\":\"null result\"}");
    if (res) free(res);
    return out;
}

JNIEXPORT void JNICALL
Java_io_github_georgexie2333_usque_VoraGoEngine_nativeStopTunnel(
    JNIEnv *env,
    jclass clazz) {
    (void)clazz;
    vora_go_stop_tunnel();
    clear_vpn_service(env);
}

JNIEXPORT jstring JNICALL
Java_io_github_georgexie2333_usque_VoraGoEngine_nativeGetStatusJson(
    JNIEnv *env,
    jclass clazz) {
    (void)clazz;
    char *res = vora_go_get_status_json();
    jstring out = (*env)->NewStringUTF(env, res ? res : "{\"state\":\"disconnected\"}");
    if (res) free(res);
    return out;
}

JNIEXPORT jstring JNICALL
Java_io_github_georgexie2333_usque_VoraGoEngine_nativeScanWarpEndpoints(
    JNIEnv *env,
    jclass clazz,
    jstring configDir,
    jobject vpnService,
    jint maxCandidates) {
    (void)clazz;
    set_vpn_service(env, vpnService);

    const char *dir = configDir ? (*env)->GetStringUTFChars(env, configDir, NULL) : "";
    char *res = vora_go_scan_warp_endpoints((char *)dir, (int)maxCandidates);
    if (configDir && dir) (*env)->ReleaseStringUTFChars(env, configDir, dir);

    jstring out = (*env)->NewStringUTF(env, res ? res : "{\"endpoints\":[],\"count\":0}");
    if (res) free(res);
    return out;
}

JNIEXPORT jstring JNICALL
Java_io_github_georgexie2333_usque_VoraGoEngine_nativeAttachPsiphonTun(
    JNIEnv *env,
    jclass clazz,
    jint tunFd,
    jint mtu,
    jint psiphonPort) {
    (void)clazz;
    char *res = vora_go_attach_psiphon_tun((int)tunFd, (int)mtu, (int)psiphonPort);
    jstring out = (*env)->NewStringUTF(env, res ? res : "{\"state\":\"error\"}");
    if (res) free(res);
    return out;
}
