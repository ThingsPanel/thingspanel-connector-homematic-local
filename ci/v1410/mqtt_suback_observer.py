#!/usr/bin/env python3
"""Draft lab-only passive MQTT v3.1.1 grant observer; no raw capture on disk."""
from __future__ import annotations
import ctypes, hashlib, json, os, pathlib, re, socket, struct, sys, time
FILTER=re.compile(r'plugin/homematic-local/devices/command/svc-[0-9a-f]{32}/\+\Z')
MAX_FRAME=131072
MAX_FLOWS=128
MAX_MQTT_PENDING=64
MASK=(1<<32)-1

class TCPStream:
    """Ordered TCP/MQTT framing. Skip all non-target bodies, fail on gaps."""
    def __init__(self, initial_seq):
        self.seq=initial_seq&MASK;self.valid=True
        self.header=None;self.size=0;self.scale=1
        self.remaining=None;self.target=None;self.length_bytes=0
    @staticmethod
    def dist(a,b):return ((a-b+(1<<31))&MASK)-(1<<31)
    def feed(self,seq,data):
        if not self.valid:return []
        data=memoryview(data)
        delta=self.dist(seq,self.seq)
        if delta<0:
            if -delta>=len(data):return []
            data=data[-delta:];delta=0
        if delta>0:
            # Never buffer out-of-order bytes; would retain arbitrary traffic.
            # A capture gap makes this flow ineligible for readiness.
            self.valid=False;return []
        self.seq=(self.seq+len(data))&MASK
        out=[];i=0
        while i<len(data):
            if self.header is None:
                self.header=data[i];i+=1
            if self.remaining is None:
                while i<len(data):
                    b=data[i];i+=1;self.length_bytes+=1
                    self.size+=(b&127)*self.scale;self.scale*=128
                    if self.length_bytes>4 or self.size>MAX_FRAME:
                        self.valid=False;return []
                    if not b&128:
                        self.remaining=self.size
                        if self.header in (0x82,0x90) and self.size<=512:
                            self.target=bytearray()
                        break
                if self.remaining is None:break
            take=min(self.remaining,len(data)-i)
            if self.target is not None:self.target.extend(data[i:i+take])
            # No CONNECT/PUBLISH/CONNACK/other message body is copied or retained.
            i+=take;self.remaining-=take
            if self.remaining==0:
                if self.target is not None:out.append((self.header,bytes(self.target)))
                self.header=None;self.size=0;self.scale=1
                self.remaining=None;self.target=None;self.length_bytes=0
        return out

class Flow:
    def __init__(self, seq, syn_ns):
        self.syn_ns=syn_ns
        self.c2s=TCPStream((seq+1)&MASK);self.s2c=None
        self.requests={};self.grants={}
    def frame(self, direction, head, body, received_ns):
        if direction=='client' and head==0x82:
            if len(body)<5:return
            mid=int.from_bytes(body[:2],'big');n=int.from_bytes(body[2:4],'big')
            if not mid or len(body)!=5+n:return
            try: topic=body[4:4+n].decode('ascii')
            except UnicodeDecodeError:return
            if body[-1]!=1 or not FILTER.fullmatch(topic):return
            if len(self.requests)>=MAX_MQTT_PENDING and mid not in self.requests:return
            if mid in self.requests and self.requests[mid]!=topic:
                self.grants.clear();self.requests.clear();self.c2s.valid=False;return
            self.requests[mid]=topic;self.grants.pop(topic,None)
            return "subscribe"
        elif direction=='broker' and head==0x90 and len(body)==3:
            mid=int.from_bytes(body[:2],'big');topic=self.requests.pop(mid,None)
            if topic is not None:
                if body[2]==1 and received_ns>=self.syn_ns:
                    self.grants[topic]=received_ns;return "suback_granted"
                else:
                    self.grants.pop(topic,None);return "suback_denied"
    def healthy(self):
        return self.c2s.valid and self.s2c is not None and self.s2c.valid

class Observer:
    def __init__(self):
        self.flows={}
        self.stats={k:0 for k in ('syn','subscribe','suback_granted','suback_denied','invalid_flow','timestamp_invalid')}
    def packet(self,client_port,direction,seq,flags,data,received_ns=None):
        # Pure fixture tests may supply synthetic time; live capture always
        # supplies Linux kernel packet receive timestamp from ancillary data.
        if received_ns is None:received_ns=time.time_ns()
        if type(received_ns) is not int or received_ns<=0:return
        syn=bool(flags&2);ack=bool(flags&16)
        if flags&5: # FIN or RST, cannot prove active subscription any longer.
            self.flows.pop(client_port,None);return
        if direction=='client' and syn and not ack:
            # A repeated SYN with unchanged initial sequence must not erase
            # a flow already initialized by the first SYN.
            active=self.flows.get(client_port)
            if active is None or active.c2s.seq!=(seq+1)&MASK:
                if len(self.flows)<MAX_FLOWS or active is not None:
                    self.flows[client_port]=Flow(seq,received_ns);self.stats["syn"]+=1
        f=self.flows.get(client_port)
        if f is None:return
        if direction=='broker' and syn and ack:
            if f.s2c is None:f.s2c=TCPStream((seq+1)&MASK)
        stream=f.c2s if direction=='client' else f.s2c
        if stream is None:return
        if data:
            for head,body in stream.feed((seq+int(syn))&MASK,data):
                event=f.frame(direction,head,body,received_ns)
                if event in self.stats:self.stats[event]+=1
        if not stream.valid:
            self.flows.pop(client_port,None);self.stats["invalid_flow"]+=1
    def unique_grants(self):
        candidates={}
        for flow in self.flows.values():
            if flow.healthy():
                for topic,grant_ns in flow.grants.items():
                    candidates.setdefault(topic,[]).append({'syn':flow.syn_ns,'grant':grant_ns})
        return {topic:rows[0] for topic,rows in candidates.items() if len(rows)==1}
    def granted(self):return sorted(self.unique_grants())
    def state(self):
        rows=self.unique_grants()
        epochs={hashlib.sha256(topic.encode('ascii')).hexdigest():value for topic,value in rows.items()}
        return {'ready':True,'grant_sha256':sorted(epochs),'grant_epoch_ns':epochs,'stats':dict(self.stats)}

def ethernet_tcp(frame,plugin,broker):
    # Ethernet + IPv4, on the isolated bridge. Drop IP fragments and foreign
    # traffic; ignore IPv6/VLAN because fixture network is pinned IPv4/veth.
    if len(frame)<54 or frame[12:14]!=b'\x08\x00':return None
    ip=memoryview(frame)[14:];ihl=(ip[0]&15)*4
    if ip[0]>>4!=4 or ihl<20 or len(ip)<ihl+20 or ip[9]!=6:return None
    total=int.from_bytes(ip[2:4],'big')
    if total<ihl+20 or total>len(ip) or int.from_bytes(ip[6:8],'big')&0x3fff:return None
    a,b=ip[12:16],ip[16:20];tcp=ip[ihl:total]
    src,dst,seq=struct.unpack('!HHI',tcp[:8]);off=(tcp[12]>>4)*4
    if off<20 or off>len(tcp):return None
    if a==plugin and b==broker and dst==1883:direction,port='client',src
    elif a==broker and b==plugin and src==1883:direction,port='broker',dst
    else:return None
    return port,direction,seq,tcp[13],tcp[off:]

def bpf_program(plugin,broker):
    """Classic socket BPF: admit IPv4 TCP only for exact peer IP/port pair."""
    # cBPF opcodes (linux/filter.h): LD H/W/B ABS, LDX B MSH,
    # LD H IND, JMP JEQ K, RET K. Forward labels only.
    src=int.from_bytes(plugin,'big');dst=int.from_bytes(broker,'big')
    draft=[
      ('ins',0x28,12),('eq',0x0800,'next','reject'),
      ('ins',0x30,23),('eq',6,'next','reject'),
      ('ins',0x20,26),('eq',src,'client','broker'),
      ('label','client'),('ins',0x20,30),('eq',dst,'next','reject'),
      ('ins',0xb1,14),('ins',0x48,16),('eq',1883,'accept','reject'),
      ('label','broker'),('eq',dst,'next','reject'),
      ('ins',0x20,30),('eq',src,'next','reject'),
      ('ins',0xb1,14),('ins',0x48,14),('eq',1883,'accept','reject'),
      ('label','accept'),('ins',0x06,65535),
      ('label','reject'),('ins',0x06,0),
    ]
    labels={};flat=[]
    for item in draft:
        if item[0]=='label':labels[item[1]]=len(flat)
        else:flat.append(item)
    def offset(label,i):return 0 if label=='next' else labels[label]-i-1
    result=[]
    for i,item in enumerate(flat):
        if item[0]=='eq':
            a,b=offset(item[2],i),offset(item[3],i)
            assert 0<=a<=255 and 0<=b<=255
            result.append((0x15,a,b,item[1]))
        else:result.append((item[1],0,0,item[2]))
    return result

def attach_peer_filter(sock,plugin,broker):
    class Ins(ctypes.Structure):
        _fields_=[('code',ctypes.c_ushort),('jt',ctypes.c_ubyte),('jf',ctypes.c_ubyte),('k',ctypes.c_uint32)]
    class Program(ctypes.Structure):
        _fields_=[('len',ctypes.c_ushort),('filter',ctypes.POINTER(Ins))]
    rows=bpf_program(plugin,broker);instructions=(Ins*len(rows))(*(Ins(*r) for r in rows))
    program=Program(len(rows),instructions)
    libc=ctypes.CDLL(None,use_errno=True)
    libc.setsockopt.argtypes=[ctypes.c_int,ctypes.c_int,ctypes.c_int,ctypes.c_void_p,ctypes.c_uint32]
    libc.setsockopt.restype=ctypes.c_int
    if libc.setsockopt(sock.fileno(),socket.SOL_SOCKET,26,ctypes.byref(program),ctypes.sizeof(program))!=0:
        raise OSError(ctypes.get_errno(),'isolated capture peer filter unavailable')

def capture(interface,ifindex,plugin,broker,path):
    assert sys.platform.startswith('linux') and os.geteuid()==0
    assert os.environ.get('GITHUB_ACTIONS')=='true' and os.environ.get('RUNNER_OS')=='Linux' and os.environ.get('RUNNER_ARCH')=='X64'
    assert re.fullmatch(r'tp819-ci-[0-9]+-[0-9]+',os.environ.get('TP819_PROJECT',''))
    path=pathlib.Path(path).resolve()
    expected=pathlib.Path(os.environ['RUNNER_TEMP'])/os.environ['TP819_PROJECT']/'private'/'mqtt-grants.json'
    assert path==expected.resolve()
    plugin,broker=socket.inet_aton(plugin),socket.inet_aton(broker)
    # The exact stable candidate host veth peer is chosen and independently
    # verified by the harness against the unique isolated network. No
    # capture on a global interface and no promiscuous mode.
    assert re.fullmatch(r'veth[0-9a-f]+',interface) and int(ifindex)>0 and socket.if_nametoindex(interface)==int(ifindex)
    sock=socket.socket(socket.AF_PACKET,socket.SOCK_RAW,0)
    attach_peer_filter(sock,plugin,broker)
    # Linux x86_64 SO_TIMESTAMPNS/SCM_TIMESTAMPNS=35. Kernel event time,
    # not delayed userspace dequeue time, is required for the new broker epoch.
    sock.setsockopt(socket.SOL_SOCKET,35,1)
    sock.bind((interface,0x0800))
    assert socket.if_nametoindex(interface)==int(ifindex)
    ob=Observer();last=None
    def save():
        nonlocal last
        value=ob.state()
        if last==value:return
        tmp=path.with_suffix('.tmp')
        fd=os.open(tmp,os.O_WRONLY|os.O_CREAT|os.O_TRUNC,0o600)
        with os.fdopen(fd,'w') as f:json.dump(value,f)
        os.replace(tmp,path);last=value
    save()
    scratch=bytearray(65535)
    while True:
        n,anc,flags,_=sock.recvmsg_into([scratch],socket.CMSG_SPACE(16))
        try:
            p=ethernet_tcp(memoryview(scratch)[:n],plugin,broker)
            if not p:
                # Kernel BPF admitted the exact peer pair. An unparseable
                # matching packet or capture truncation is ambiguous.
                ob.flows.clear();ob.stats["invalid_flow"]+=1;save();continue
            stamps=[struct.unpack('@ll',data) for level,typ,data in anc if level==socket.SOL_SOCKET and typ==35 and len(data)==16]
            if flags&(socket.MSG_TRUNC|socket.MSG_CTRUNC) or len(stamps)!=1:
                # Matching flow cannot be trusted if kernel timestamp is absent.
                ob.flows.pop(p[0],None);ob.stats["timestamp_invalid"]+=1;save();continue
            sec,nsec=stamps[0]
            if sec<=0 or not 0<=nsec<10**9:
                ob.flows.pop(p[0],None);ob.stats["timestamp_invalid"]+=1;save();continue
            ob.packet(*p,received_ns=sec*10**9+nsec);save()
        finally:
            # The raw packet exists only in this reusable receive buffer.
            # Discard immediately; never dump, log or persist it.
            scratch[:min(n,len(scratch))]=b'\0'*min(n,len(scratch))

if __name__=='__main__':
    if len(sys.argv)!=6:raise SystemExit('lab arguments required')
    capture(*sys.argv[1:])
