import unittest
from mqtt_suback_observer import Observer, TCPStream
filter='plugin/homematic-local/devices/command/svc-'+'a'*32+'/+'
def mqtt(h,b):
    assert len(b)<128
    return bytes([h,len(b)])+b
def sub(id=7,q=1,topic=filter):
    f=topic.encode();return mqtt(0x82,id.to_bytes(2,'big')+len(f).to_bytes(2,'big')+f+bytes([q]))
def ack(id=7,q=1):return mqtt(0x90,id.to_bytes(2,'big')+bytes([q]))
class Tests(unittest.TestCase):
    def start(self):
        o=Observer();o.packet(12000,'client',100,2,b'');o.packet(12000,'broker',500,18,b'');return o
    def test_actual_reject_then_grant(self):
        o=self.start();a=sub();o.packet(12000,'client',101,16,a[:5]);o.packet(12000,'client',106,16,a[5:]);o.packet(12000,'broker',501,16,ack(q=128))
        self.assertEqual(o.granted(),[])
        o.packet(12000,'client',101+len(a),16,a)
        o.packet(12000,'broker',506,16,ack())
        self.assertEqual(o.granted(),[filter])
        o.packet(12000,'client',101+2*len(a),1,b'')
        self.assertEqual(o.granted(),[])
    def test_no_wrong_qos_or_connection(self):
        o=self.start();a=sub();o.packet(12000,'client',101,16,a)
        o.packet(12001,'broker',501,16,ack()) # unrelated
        self.assertEqual(o.granted(),[])
        o.packet(12000,'broker',501,16,ack(id=8))
        self.assertEqual(o.granted(),[])
        o.packet(12000,'broker',506,16,ack(q=0))
        self.assertEqual(o.granted(),[])
    def test_retransmission_and_coalescence(self):
        o=self.start();a=sub();skip=mqtt(0x10,b'fixture credential bytes never written')
        o.packet(12000,'client',101,16,skip+a[:3])
        o.packet(12000,'client',101,16,skip+a[:3])
        o.packet(12000,'client',101+len(skip)+3,16,a[3:])
        o.packet(12000,'broker',501,16,ack()[:2]);o.packet(12000,'broker',503,16,ack()[2:])
        self.assertEqual(o.granted(),[filter])
    def test_out_of_order_gap_fails_closed(self):
        o=self.start();a=sub();o.packet(12000,'client',106,16,a[5:]);o.packet(12000,'client',101,16,a[:5]);o.packet(12000,'broker',501,16,ack())
        self.assertEqual(o.granted(),[])
    def test_non_target_body_not_retained(self):
        stream=TCPStream(10)
        a=mqtt(0x10,b'synthetic sensitive material not retained')
        self.assertEqual(stream.feed(10,a[:14]),[])
        self.assertIsNone(stream.target)
        self.assertGreater(stream.remaining,0)
        self.assertEqual(stream.feed(24,a[14:]),[])
        self.assertIsNone(stream.target)
        self.assertIsNone(stream.header)
    def test_unobserved_syn(self):
        o=Observer();o.packet(12000,'client',101,16,sub());o.packet(12000,'broker',501,16,ack())
        self.assertEqual(o.granted(),[])
    def test_wrong_filter(self):
        o=self.start();o.packet(12000,'client',101,16,sub(topic='plugin/homematic-local/devices/command/+/+'));o.packet(12000,'broker',501,16,ack())
        self.assertEqual(o.granted(),[])

class PacketFilterTests(unittest.TestCase):
    # Small cBPF interpreter for precisely the instruction set emitted above.
    def execute(self,program,frame):
        acc=x=pc=0
        while pc<len(program):
            op,jt,jf,k=program[pc]
            if op in (0x28,0x30,0x20,0x48):
                size={0x28:2,0x30:1,0x20:4,0x48:2}[op]
                start=k+(x if op==0x48 else 0)
                if start+size>len(frame):return 0
                acc=int.from_bytes(frame[start:start+size],'big')
            elif op==0xb1:
                if k>=len(frame):return 0
                x=(frame[k]&15)*4
            elif op==0x15:
                pc+=1+(jt if acc==k else jf);continue
            elif op==0x06:return k
            else:raise AssertionError('unknown filter instruction')
            pc+=1
        return 0
    def fixture(self,src,dst,sport,dport):
        import struct
        payload=sub()
        eth=b'\0'*12+b'\x08\x00'
        ip=struct.pack('!BBHHHBBH4s4s',0x45,0,40+len(payload),0,0,64,6,0,src,dst)
        tcp=struct.pack('!HHIIBBHHH',sport,dport,101,0,0x50,16,4096,0,0)
        return eth+ip+tcp+payload
    def test_exact_peer_ip_and_port(self):
        from mqtt_suback_observer import bpf_program, ethernet_tcp
        p=b'\xac\x1f\xdb\xf1';b=b'\xac\x1f\xdb\xf0';other=b'\xac\x1f\xdb\xe0'
        prog=bpf_program(p,b)
        for src,dst,sp,dp,allowed in [(p,b,12000,1883,True),(b,p,1883,12000,True),(other,b,12000,1883,False),(p,b,12000,9801,False),(b,p,9801,12000,False),(p,other,12000,1883,False)]:
            frame=self.fixture(src,dst,sp,dp)
            self.assertEqual(self.execute(prog,frame)>0,allowed)
            self.assertEqual(ethernet_tcp(frame,p,b) is not None,allowed)


class PassiveSafetyTests(unittest.TestCase):
    def test_no_socket_transmission_or_raw_dump(self):
        import ast,pathlib
        p=pathlib.Path(__file__).with_name('mqtt_suback_observer.py')
        tree=ast.parse(p.read_text())
        methods={n.func.attr for n in ast.walk(tree) if isinstance(n,ast.Call) and isinstance(n.func,ast.Attribute)}
        self.assertIn('recvmsg_into',methods)
        self.assertIn('bind',methods)
        self.assertFalse(methods & {'send','sendall','sendto','sendmsg','connect','connect_ex','recv','recvfrom','recvmsg','write','write_bytes','writelines','dump_packet'})
        imports={n.module for n in ast.walk(tree) if isinstance(n,ast.ImportFrom)}
        imports.update(a.name for n in ast.walk(tree) if isinstance(n,ast.Import) for a in n.names)
        self.assertFalse(imports & {'subprocess','requests','urllib','http','pcap','scapy'})
        # The capture writes only the fixed ready/hashed grant dictionary.
        self.assertEqual(len([n for n in ast.walk(tree) if isinstance(n,ast.Call) and isinstance(n.func,ast.Attribute) and n.func.attr=='dump']),1)


class EpochObserverTests(unittest.TestCase):
    def test_same_filter_multiple_active_flows_fail_closed(self):
        o=Observer()
        def connect(port,ts):
            o.packet(port,'client',100,2,b'',received_ns=ts)
            o.packet(port,'broker',500,18,b'',received_ns=ts+1)
            o.packet(port,'client',101,16,sub(),received_ns=ts+2)
            o.packet(port,'broker',501,16,ack(),received_ns=ts+3)
        connect(12000,1000);self.assertEqual(o.granted(),[filter])
        connect(12001,2000);self.assertEqual(o.granted(),[])
        o.packet(12000,'client',101+len(sub()),1,b'',received_ns=3000)
        self.assertEqual(o.granted(),[filter])
        self.assertEqual(next(iter(o.state()['grant_epoch_ns'].values())),{'syn':2000,'grant':2003})

if __name__=='__main__':unittest.main()
