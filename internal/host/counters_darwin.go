//go:build darwin && cgo

package host

/*
#cgo LDFLAGS: -framework IOKit -framework CoreFoundation
#include <mach/mach.h>
#include <mach/mach_time.h>
#include <sys/types.h>
#include <sys/sysctl.h>
#include <sys/mount.h>
#include <sys/time.h>
#include <net/if.h>
#include <net/route.h>
#include <net/if_dl.h>
#include <stdlib.h>
#include <string.h>
#include <IOKit/IOKitLib.h>
#include <CoreFoundation/CoreFoundation.h>

typedef struct {
 uint64_t busy,total,ram,used,disk,avail,rx,tx,rd,wr;
 int netOK,ioOK;
 int64_t uptime;
} snapshot;

static void network(snapshot *s) {
 int mib[] = {CTL_NET,PF_ROUTE,0,0,NET_RT_IFLIST2,0};
 size_t size=0;
 if(sysctl(mib,6,NULL,&size,NULL,0)<0 || !size || size>16*1024*1024) return;
 char *buf=malloc(size);
 if(!buf) return;
 if(sysctl(mib,6,buf,&size,NULL,0)==0){
   for(char *ptr=buf;ptr+sizeof(struct rt_msghdr)<=buf+size;){
     struct if_msghdr2 *m=(struct if_msghdr2*)ptr;
     int len=m->ifm_msglen;
     if(!len||len>buf+size-ptr)break;
     ptr+=len;
     if(m->ifm_type!=RTM_IFINFO2||len<sizeof(*m)||!(m->ifm_flags&IFF_UP))continue;
     char name[IF_NAMESIZE];
     // Count the physical interfaces once. Exclude loopback, bridges and VPNs.
     if(!if_indextoname(m->ifm_index,name)||strncmp(name,"en",2))continue;
     s->rx+=m->ifm_data.ifi_ibytes;s->tx+=m->ifm_data.ifi_obytes;s->netOK=1;
   }
 }
 free(buf);
}
static void storage(snapshot *s){
 io_iterator_t it=0;
 if(IOServiceGetMatchingServices(kIOMainPortDefault,IOServiceMatching("IOBlockStorageDriver"),&it)!=KERN_SUCCESS)return;
 io_object_t obj;
 while((obj=IOIteratorNext(it))){
   CFTypeRef stats=IORegistryEntryCreateCFProperty(obj,CFSTR("Statistics"),kCFAllocatorDefault,0);
   if(stats && CFGetTypeID(stats)==CFDictionaryGetTypeID()){
     CFNumberRef r=CFDictionaryGetValue(stats,CFSTR("Bytes (Read)"));
     CFNumberRef w=CFDictionaryGetValue(stats,CFSTR("Bytes (Write)"));
     int64_t a=0,b=0;
     if(r&&w&&CFNumberGetValue(r,kCFNumberSInt64Type,&a)&&CFNumberGetValue(w,kCFNumberSInt64Type,&b)){
       s->rd+=a;s->wr+=b;s->ioOK=1;
     }
   }
   if(stats)CFRelease(stats);
   IOObjectRelease(obj);
 }
 IOObjectRelease(it);
}

static snapshot sampleMac(void){
 snapshot s={0};
 mach_port_t host=mach_host_self();
 // Sum per-processor ticks. HOST_CPU_LOAD_INFO may return cached totals
 // on consecutive reads and conceal short activity on Apple Silicon.
 processor_info_array_t array=NULL;
 natural_t cores=0;
 mach_msg_type_number_t n=0;
 if(host_processor_info(host,PROCESSOR_CPU_LOAD_INFO,&cores,&array,&n)==KERN_SUCCESS){
    processor_cpu_load_info_t info=(processor_cpu_load_info_t)array;
    uint64_t idle=0;
    for(natural_t i=0;i<cores;i++){
       s.busy+=(uint64_t)info[i].cpu_ticks[CPU_STATE_USER]+info[i].cpu_ticks[CPU_STATE_SYSTEM]+info[i].cpu_ticks[CPU_STATE_NICE];
       idle+=info[i].cpu_ticks[CPU_STATE_IDLE];
    }
    s.total=s.busy+idle;
    vm_deallocate(mach_task_self(),(vm_address_t)array,n*sizeof(integer_t));
 }
 size_t len=sizeof(s.ram);
 sysctlbyname("hw.memsize",&s.ram,&len,NULL,0);
 vm_statistics64_data_t vm={0};
 n=HOST_VM_INFO64_COUNT;
 if(host_statistics64(host,HOST_VM_INFO64,(host_info64_t)&vm,&n)==KERN_SUCCESS){
   s.used=((uint64_t)vm.active_count+vm.wire_count+vm.compressor_page_count)*vm_kernel_page_size;
 }else{s.ram=0;}
 mach_port_deallocate(mach_task_self(),host);
 struct statfs fs;
 if(statfs("/System/Volumes/Data",&fs)==0||statfs("/",&fs)==0){
   s.disk=fs.f_blocks*fs.f_bsize; s.avail=fs.f_bavail*fs.f_bsize;
 }
 mach_timebase_info_data_t scale;
 if(mach_timebase_info(&scale)==KERN_SUCCESS && scale.denom)
   s.uptime=(int64_t)((double)mach_continuous_time() * scale.numer / scale.denom / 1e9);
 network(&s);storage(&s);
 return s;
}
*/
import "C"

func counters() raw {
	v := C.sampleMac()
	r := raw{busy: uint64(v.busy), total: uint64(v.total), rx: uint64(v.rx), tx: uint64(v.tx), read: uint64(v.rd), write: uint64(v.wr), netOK: v.netOK != 0, ioOK: v.ioOK != 0}
	r.host.MemoryTotal = uint64(v.ram)
	r.host.MemoryUsed = min(uint64(v.used), r.host.MemoryTotal)
	r.host.DiskTotal = uint64(v.disk)
	r.host.DiskUsed = r.host.DiskTotal - min(r.host.DiskTotal, uint64(v.avail))
	r.host.Uptime = int64(v.uptime)
	return r
}
